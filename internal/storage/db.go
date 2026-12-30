// Package storage keeps the news feed in one SQLite file.
package storage

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/url"

	_ "modernc.org/sqlite" // registers the "sqlite" driver
)

//go:generate go run github.com/sqlc-dev/sqlc/cmd/sqlc@v1.32.0 generate -f ../../sqlc.yaml

//go:embed migrations/*.sql
var migrationFiles embed.FS

// DB is an open database with an up-to-date schema.
type DB struct {
	sql *sql.DB
}

// Open opens the file, creating it if needed, and applies pending migrations.
func Open(ctx context.Context, path string) (*DB, error) {
	pragmas := url.Values{"_pragma": {
		"busy_timeout(5000)",
		// SQLite ignores auto_vacuum once the file has content, and switching to
		// WAL already writes to it, so the order matters.
		"auto_vacuum(INCREMENTAL)",
		"journal_mode(WAL)",
		"foreign_keys(1)",
	}}
	escaped := (&url.URL{Path: path}).EscapedPath()
	conn, err := sql.Open("sqlite", "file:"+escaped+"?"+pragmas.Encode())
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	// SQLite allows one writer. A single connection makes goroutines queue for it
	// here, so they never see SQLITE_BUSY from each other.
	conn.SetMaxOpenConns(1)

	if err := migrate(ctx, conn); err != nil {
		return nil, errors.Join(fmt.Errorf("migrate database: %w", err), conn.Close())
	}
	return &DB{sql: conn}, nil
}

// Close closes the database.
func (db *DB) Close() error { return db.sql.Close() }

// migrate applies the files in migrations/ in name order. The number of applied
// files is kept in SQLite's own user_version field.
func migrate(ctx context.Context, conn *sql.DB) error {
	files, err := fs.Glob(migrationFiles, "migrations/*.sql")
	if err != nil {
		return err
	}
	var applied int
	if err := conn.QueryRowContext(ctx, "PRAGMA user_version").Scan(&applied); err != nil {
		return err
	}
	if applied > len(files) {
		return fmt.Errorf("schema version %d is newer than this program's %d", applied, len(files))
	}
	for i, file := range files[applied:] {
		script, err := migrationFiles.ReadFile(file)
		if err != nil {
			return err
		}
		version := applied + i + 1
		err = inTx(ctx, conn, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, string(script)); err != nil {
				return err
			}
			// PRAGMA takes no bound parameters.
			_, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", version))
			return err
		})
		if err != nil {
			return fmt.Errorf("%s: %w", file, err)
		}
	}
	return nil
}

func inTx(ctx context.Context, conn *sql.DB, do func(*sql.Tx) error) error {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }() // does nothing after a commit
	if err := do(tx); err != nil {
		return err
	}
	return tx.Commit()
}
