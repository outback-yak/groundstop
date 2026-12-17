package client

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strconv"

	"github.com/outback-yak/groundstop/internal/api"
)

// The workspace's routes (docs/API.md "The workspace").

func changesPath(id string, n int, what string) string {
	return sandboxPath(id) + "/changes/" + strconv.Itoa(n) + "/" + what
}

// Changes returns a sandbox's pending change set.
func (c *Client) Changes(ctx context.Context, id string) (api.ChangeSet, error) {
	var out api.ChangeSet
	return out, c.do(ctx, http.MethodGet, sandboxPath(id)+"/changes", nil, &out)
}

// Collect collects a running sandbox's workspace now.
func (c *Client) Collect(ctx context.Context, id string) (api.ChangeSet, error) {
	var out api.ChangeSet
	return out, c.do(ctx, http.MethodPost, sandboxPath(id)+"/collect", nil, &out)
}

// Diff returns one file of change set n, old and new.
func (c *Client) Diff(ctx context.Context, id string, n int, path string) (api.FileDiff, error) {
	var out api.FileDiff
	return out, c.do(ctx, http.MethodGet, changesPath(id, n, "diff")+"?path="+url.QueryEscape(path), nil, &out)
}

// ChangedFile returns the bytes of one side ("new" or "old") of a file of
// change set n, and the type the daemon served them as.
func (c *Client) ChangedFile(ctx context.Context, id string, n int, path, side string) ([]byte, string, error) {
	q := url.Values{"path": {path}, "side": {side}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+changesPath(id, n, "file")+"?"+q.Encode(), nil)
	if err != nil {
		return nil, "", err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, "", classify(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, "", readError(resp)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 9<<20))
	return b, resp.Header.Get("Content-Type"), err
}

// Apply writes change set n into the project folder.
func (c *Client) Apply(ctx context.Context, id string, n int, req api.ApplyRequest) (api.ApplyResult, error) {
	var out api.ApplyResult
	return out, c.do(ctx, http.MethodPost, changesPath(id, n, "apply"), req, &out)
}

// Discard drops change set n.
func (c *Client) Discard(ctx context.Context, id string, n int) (api.Discarded, error) {
	var out api.Discarded
	return out, c.do(ctx, http.MethodPost, changesPath(id, n, "discard"), nil, &out)
}
