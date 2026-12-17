package supervisor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/outback-yak/groundstop/internal/guest"
)

// ErrNoSuchQuestion means no question of the agent waits by that identifier.
var ErrNoSuchQuestion = errors.New("no such question waits")

// RequestError is a request the supervisor refused as it was asked: its
// message says why, in words for the user.
type RequestError struct {
	TooLarge bool
	Message  string
}

func (e *RequestError) Error() string { return e.Message }

// SendMessage hands the agent one message from the user, with images.
func (c *Client) SendMessage(text string, images []guest.Image) error {
	return c.channel(routeChannelMessage, map[string]any{"text": text, "images": images})
}

// Abort ends the agent's turn where it is.
func (c *Client) Abort() error { return c.channel(routeAbort, map[string]any{}) }

// SetThinking sets the agent's thinking level.
func (c *Client) SetThinking(level string) error {
	return c.channel(routeThinking, map[string]any{"level": level})
}

// SetApprovalMode sets whether the agent's questions wait for the user.
func (c *Client) SetApprovalMode(mode string) error {
	return c.channel(routeApprovalMode, map[string]any{"mode": mode})
}

// Answer answers one question that waits, by the identifier the sandbox's
// state shows for it.
func (c *Client) Answer(id string, approve bool) error {
	return c.channel(routeAnswer, map[string]any{"id": id, "approve": approve})
}

// Compact asks the agent to compact its context now.
func (c *Client) Compact(keep string) error {
	return c.channel(routeCompact, map[string]any{"keep": keep})
}

// SetAutoCompaction turns the agent's automatic compaction on or off.
func (c *Client) SetAutoCompaction(enabled bool) error {
	return c.channel(routeAutoCompaction, map[string]any{"enabled": enabled})
}

func (c *Client) channel(route string, body any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	resp, err := c.http.Post("http://supervisor"+route, "application/json", bytes.NewReader(b))
	if err != nil {
		return classify(err)
	}
	defer resp.Body.Close()
	text, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	msg := strings.TrimSpace(string(text))
	switch resp.StatusCode {
	case http.StatusOK, http.StatusAccepted:
		return nil
	case http.StatusConflict:
		return ErrNotRunning
	case http.StatusNotFound:
		if route == routeAnswer {
			return ErrNoSuchQuestion
		}
	case http.StatusBadRequest:
		return &RequestError{Message: msg}
	case http.StatusRequestEntityTooLarge:
		return &RequestError{TooLarge: true, Message: msg}
	}
	return errors.New("supervisor: unexpected answer " + resp.Status)
}

// Live opens the stream of what the agent is writing, as server-sent
// events. It lasts until ctx is done or the sandbox stops, so it is not
// bounded by the client's timeout.
func (c *Client) Live(ctx context.Context) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://supervisor"+routeLive, nil)
	if err != nil {
		return nil, err
	}
	resp, err := (&http.Client{Transport: c.http.Transport}).Do(req)
	if err != nil {
		return nil, classify(err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, errors.New("supervisor: unexpected answer " + resp.Status)
	}
	return resp.Body, nil
}
