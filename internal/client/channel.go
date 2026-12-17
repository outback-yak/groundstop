package client

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/outback-yak/groundstop/internal/api"
)

// The agent channel (docs/API.md).

// SendMessage hands the agent of a sandbox one message with images.
func (c *Client) SendMessage(ctx context.Context, id string, req api.ChannelMessageRequest) (api.Sandbox, error) {
	var sb api.Sandbox
	return sb, c.do(ctx, http.MethodPost, sandboxPath(id)+"/messages", req, &sb)
}

// Abort ends the agent's turn where it is.
func (c *Client) Abort(ctx context.Context, id string) (api.Sandbox, error) {
	var sb api.Sandbox
	return sb, c.do(ctx, http.MethodPost, sandboxPath(id)+"/abort", struct{}{}, &sb)
}

// SetThinking sets the agent's thinking level.
func (c *Client) SetThinking(ctx context.Context, id, level string) (api.Sandbox, error) {
	var sb api.Sandbox
	return sb, c.do(ctx, http.MethodPost, sandboxPath(id)+"/thinking", api.ThinkingRequest{Level: level}, &sb)
}

// SetApprovalMode sets whether the agent's questions wait for the user.
func (c *Client) SetApprovalMode(ctx context.Context, id, mode string) (api.Sandbox, error) {
	var sb api.Sandbox
	return sb, c.do(ctx, http.MethodPost, sandboxPath(id)+"/approval-mode", api.ApprovalModeRequest{Mode: mode}, &sb)
}

// Answer answers one of the agent's questions that waits.
func (c *Client) Answer(ctx context.Context, id, approval string, approve bool) (api.Sandbox, error) {
	var sb api.Sandbox
	return sb, c.do(ctx, http.MethodPost, sandboxPath(id)+"/approvals/"+url.PathEscape(approval), api.AnswerRequest{Approve: &approve}, &sb)
}

// Compact asks the agent to compact its context now.
func (c *Client) Compact(ctx context.Context, id, keep string) (api.Sandbox, error) {
	var sb api.Sandbox
	return sb, c.do(ctx, http.MethodPost, sandboxPath(id)+"/compact", api.CompactRequest{Keep: keep}, &sb)
}

// SetAutoCompaction turns the agent's automatic compaction on or off.
func (c *Client) SetAutoCompaction(ctx context.Context, id string, enabled bool) (api.Sandbox, error) {
	var sb api.Sandbox
	return sb, c.do(ctx, http.MethodPost, sandboxPath(id)+"/auto-compaction", api.AutoCompactionRequest{Enabled: &enabled}, &sb)
}

// LiveEvent is one event of GET live: its name and its data, one JSON
// object of guest text.
type LiveEvent struct {
	Name string
	Data []byte
}

// Live streams what the agent of a sandbox is writing until ctx is done or
// the stream ends.
func (c *Client) Live(ctx context.Context, id string, fn func(LiveEvent) error) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+sandboxPath(id)+"/live", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	resp, err := c.http.Do(req)
	if err != nil {
		return classify(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return readError(resp)
	}
	br := bufio.NewReaderSize(resp.Body, 1<<20)
	var ev LiveEvent
	for {
		line, err := br.ReadSlice('\n')
		if err == bufio.ErrBufferFull {
			return errors.New("live stream: a line is too long")
		}
		if err != nil {
			if ctx.Err() != nil || err == io.EOF {
				return nil
			}
			return err
		}
		text := strings.TrimRight(string(line), "\r\n")
		switch {
		case text == "":
			if ev.Name != "" {
				if err := fn(ev); err != nil {
					return err
				}
			}
			ev = LiveEvent{}
		case strings.HasPrefix(text, "event: "):
			ev.Name = text[7:]
		case strings.HasPrefix(text, "data: "):
			ev.Data = []byte(text[6:])
		}
	}
}
