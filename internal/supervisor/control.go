package supervisor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"time"

	"github.com/outback-yak/groundstop/internal/store"
)

// The routes of a supervisor's control socket. They are private to
// Groundstop: only the daemon calls them, and they may change with any release.
const (
	routeStatus = "/status"
	routeStop   = "/stop"
	routeSend   = "/message"
)

// maxMessage is the largest message for the agent the supervisor takes.
const maxMessage = 1 << 20

func (s *Supervisor) handleControl(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == routeStatus && r.Method == http.MethodGet:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(s.Status())
	case r.URL.Path == routeStop && r.Method == http.MethodPost:
		s.RequestStop()
		w.WriteHeader(http.StatusAccepted)
	case r.URL.Path == routeSend && r.Method == http.MethodPost:
		var body struct {
			Text string `json:"text"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxMessage)).Decode(&body); err != nil || body.Text == "" {
			http.Error(w, "a message needs text", http.StatusBadRequest)
			return
		}
		if !s.Message(body.Text) {
			http.Error(w, "the machine is not running", http.StatusConflict)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	default:
		if h, ok := s.control[r.URL.Path]; ok {
			h(w, r)
			return
		}
		http.NotFound(w, r)
	}
}

// ErrNotRunning means the sandbox's machine is off, so there is no agent to
// take a message.
var ErrNotRunning = errors.New("the sandbox's machine is not running")

// Message hands the agent one message from the user.
func (c *Client) Message(text string) error {
	body, err := json.Marshal(map[string]string{"text": text})
	if err != nil {
		return err
	}
	resp, err := c.http.Post("http://supervisor"+routeSend, "application/json", bytes.NewReader(body))
	if err != nil {
		return classify(err)
	}
	resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusAccepted:
		return nil
	case http.StatusConflict:
		return ErrNotRunning
	}
	return errors.New("supervisor: unexpected answer " + resp.Status)
}

// ErrNoSupervisor means nothing answers on a sandbox's control socket.
var ErrNoSupervisor = errors.New("no supervisor is listening")

// Client talks to the supervisor of one sandbox directory.
type Client struct {
	http *http.Client
}

// NewClient returns a client for the supervisor of the sandbox in dir. Every
// call is bounded by timeout, so a supervisor that hangs cannot hang its
// caller.
func NewClient(dir string, timeout time.Duration) *Client {
	sock := filepath.Join(dir, store.ControlSocket)
	return &Client{http: &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			DisableKeepAlives: true,
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", sock)
			},
		},
	}}
}

// Status asks the supervisor for its sandbox's state.
func (c *Client) Status() (Status, error) {
	var st Status
	resp, err := c.http.Get("http://supervisor" + routeStatus)
	if err != nil {
		return st, classify(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return st, errors.New("supervisor: unexpected answer " + resp.Status)
	}
	return st, json.NewDecoder(resp.Body).Decode(&st)
}

// Stop asks the supervisor to stop its sandbox. It returns as soon as the
// supervisor has taken the request.
func (c *Client) Stop() error {
	resp, err := c.http.Post("http://supervisor"+routeStop, "application/json", nil)
	if err != nil {
		return classify(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		return errors.New("supervisor: unexpected answer " + resp.Status)
	}
	return nil
}

// classify turns a failure to connect into ErrNoSupervisor.
func classify(err error) error {
	var op *net.OpError
	if errors.As(err, &op) && op.Op == "dial" {
		return ErrNoSupervisor
	}
	return err
}
