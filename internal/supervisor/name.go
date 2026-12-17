package supervisor

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/outback-yak/groundstop/internal/event"
)

// routeName records that the sandbox's name changed, and the model call the
// daemon made for it, if any. The daemon keeps the name itself (name.json,
// SPEC 8.1); the supervisor only writes the events, because while it lives
// it is the event log's one writer.
const routeName = "/name"

// NamedEvent is the data of a sandbox.named event.
func NamedEvent(name, source string) map[string]any {
	return map[string]any{"name": name, "source": source}
}

func (s *Supervisor) registerName() {
	s.handle(routeName, s.handleName)
}

func (s *Supervisor) handleName(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Name   string         `json:"name"`
		Source string         `json:"source"`
		Call   map[string]any `json:"call"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body); err != nil || (body.Name == "") != (body.Source == "") || (body.Name == "" && body.Call == nil) {
		http.Error(w, "a name change needs a name and its source, or the call that made none", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		http.Error(w, "the sandbox is stopping", http.StatusConflict)
		return
	}
	if body.Call != nil {
		s.record(event.TypeModelCall, body.Call, nil)
	}
	if body.Name != "" {
		s.record(event.TypeSandboxNamed, NamedEvent(body.Name, body.Source), nil)
	}
	s.writeState()
	w.WriteHeader(http.StatusNoContent)
}

// RecordName has the supervisor write a sandbox.named event, after the
// model.call event of call when it is not nil. A name that is empty writes
// only the call. ErrStopping means the supervisor no longer writes the log;
// whoever takes the lock next does.
func (c *Client) RecordName(name, source string, call map[string]any) error {
	body, err := json.Marshal(map[string]any{"name": name, "source": source, "call": call})
	if err != nil {
		return err
	}
	resp, err := c.http.Post("http://supervisor"+routeName, "application/json", bytes.NewReader(body))
	if err != nil {
		return classify(err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNoContent:
		return nil
	case http.StatusConflict:
		return ErrStopping
	default:
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		return fmt.Errorf("the supervisor did not record the name: %s", strings.TrimSpace(string(msg)))
	}
}
