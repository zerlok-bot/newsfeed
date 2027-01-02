// Package telegramtest is a Telegram for tests, without a network.
package telegramtest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path"
	"strconv"
	"sync"
)

// Token and Owner are an account that belongs to nobody.
const (
	Token = "123456:test-token_of-nobody"
	Owner = 777000111
)

// Call is a request that the bot made.
type Call struct {
	Method string
	Params map[string]string
}

// Button is a button of a keyboard.
type Button struct {
	Text string `json:"text"`
	URL  string `json:"url"`
	Data string `json:"callback_data"`
}

// Keyboard returns the rows of buttons in the request.
func (c Call) Keyboard() [][]Button {
	var markup struct {
		Rows [][]Button `json:"inline_keyboard"`
	}
	if text, ok := c.Params["reply_markup"]; ok {
		if err := json.Unmarshal([]byte(text), &markup); err != nil {
			panic(err)
		}
	}
	return markup.Rows
}

// Server answers the bot's requests as an http.RoundTripper.
type Server struct {
	// Respond, if set, may answer a request instead of the server. It returns nil to
	// leave the request to it.
	Respond func(call Call) (*Response, error)

	mu       sync.Mutex
	calls    []Call
	messages int
	updates  []json.RawMessage
	added    chan struct{}
}

// Response is an answer of Telegram.
type Response struct {
	OK          bool   `json:"ok"`
	Result      any    `json:"result,omitempty"`
	ErrorCode   int    `json:"error_code,omitempty"`
	Description string `json:"description,omitempty"`
	Parameters  any    `json:"parameters,omitempty"`
}

// NewServer returns a server that accepts everything.
func NewServer() *Server { return &Server{added: make(chan struct{}, 1)} }

// RoundTrip implements http.RoundTripper.
func (s *Server) RoundTrip(req *http.Request) (*http.Response, error) {
	if want := "/bot" + Token + "/" + path.Base(req.URL.Path); req.URL.Host != "api.telegram.org" || req.URL.Path != want {
		return nil, fmt.Errorf("unexpected request to %s", req.URL)
	}
	call := Call{Method: path.Base(req.URL.Path), Params: map[string]string{}}
	if req.ContentLength > 0 {
		if err := req.ParseMultipartForm(1 << 20); err != nil {
			return nil, err
		}
		for name, values := range req.MultipartForm.Value {
			call.Params[name] = values[0]
		}
	}
	response, err := s.answer(req, call)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(response)
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(body)), Request: req}, nil
}

func (s *Server) answer(req *http.Request, call Call) (*Response, error) {
	if call.Method == "getUpdates" {
		return s.poll(req, call)
	}
	s.mu.Lock()
	s.calls = append(s.calls, call)
	s.mu.Unlock()
	if s.Respond != nil {
		if response, err := s.Respond(call); response != nil || err != nil {
			return response, err
		}
	}
	switch call.Method {
	case "sendMessage":
		s.mu.Lock()
		defer s.mu.Unlock()
		s.messages++
		return &Response{OK: true, Result: message(Owner, s.messages)}, nil
	case "editMessageText":
		id, err := strconv.Atoi(call.Params["message_id"])
		return &Response{OK: true, Result: message(Owner, id)}, err
	default:
		return &Response{OK: true, Result: true}, nil
	}
}

// poll waits for an update with the requested number or a later one.
func (s *Server) poll(req *http.Request, call Call) (*Response, error) {
	offset, err := strconv.Atoi(call.Params["offset"])
	if err != nil {
		return nil, err
	}
	for {
		s.mu.Lock()
		if offset <= len(s.updates) {
			updates := s.updates[offset-1:]
			s.mu.Unlock()
			return &Response{OK: true, Result: updates}, nil
		}
		s.mu.Unlock()
		select {
		case <-s.added:
		case <-req.Context().Done():
			return nil, req.Context().Err()
		}
	}
}

// Press lets the bot receive the press of a button of a message in a chat.
func (s *Server) Press(chat int64, messageID int, data string) {
	s.update("callback_query", map[string]any{
		"id": "press", "from": map[string]any{"id": chat}, "message": message(chat, messageID), "data": data,
	})
}

// Write lets the bot receive a message in a chat.
func (s *Server) Write(chat int64, text string) {
	msg := message(chat, 1)
	msg["text"] = text
	s.update("message", msg)
}

func (s *Server) update(kind string, content any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := json.Marshal(map[string]any{"update_id": len(s.updates) + 1, kind: content})
	if err != nil {
		panic(err)
	}
	s.updates = append(s.updates, raw)
	select {
	case s.added <- struct{}{}:
	default:
	}
}

func message(chat int64, id int) map[string]any {
	return map[string]any{"message_id": id, "date": 1, "chat": map[string]any{"id": chat, "type": "private"}}
}

// Calls returns the requests so far, apart from those for updates.
func (s *Server) Calls() []Call {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Call(nil), s.calls...)
}
