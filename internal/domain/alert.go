package domain

import "time"

// AlertPause is how long an event stays quiet after an alert, whatever else is
// posted about it.
const AlertPause = 24 * time.Hour

// AlertID identifies an alert.
type AlertID int64

// Alert tells the owner about an event with a strong match.
type Alert struct {
	ID    AlertID
	Event EventID
	// Title is the title that matched.
	Title string
	// URL is the link to the article, and Site its normalized host.
	URL  string
	Site Site
	// Source is where the matching post came from.
	Source    SourceID
	SourceURL string
	// Rule is what matched. RuleKind and RuleValue describe it, with WordValue for
	// the word that matched together with a tool.
	Rule      RuleRef
	RuleKind  RuleKind
	RuleValue string
	WordValue string
	// Attempts is the number of times sending it has failed.
	Attempts int
}

// MuteTarget is what a mute silences: an EventID, a SourceID, a Site or a RuleRef.
type MuteTarget interface{ muteTarget() }

func (EventID) muteTarget()  {}
func (SourceID) muteTarget() {}
func (Site) muteTarget()     {}
func (RuleRef) muteTarget()  {}

// MuteScope says where a mute applies.
type MuteScope string

const (
	MuteAlerts          MuteScope = "alerts"
	MuteAlertsAndDigest MuteScope = "alerts_and_digest"
)

// Mute silences a target for some time.
type Mute struct {
	Target MuteTarget
	Scope  MuteScope
	// EndsAt is zero for a mute that never ends.
	EndsAt time.Time
}
