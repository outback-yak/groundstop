package supervisor

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/workspace"
)

// The daemon's side of the workspace's control routes. Errors the
// supervisor answers with come back as *api.Error, ready to pass on.

// WorkspaceChanges returns the pending change set.
func (c *Client) WorkspaceChanges() (api.ChangeSet, error) {
	var out api.ChangeSet
	return out, c.wsDo(http.MethodGet, routeWsChanges, nil, nil, &out)
}

// WorkspaceCollect collects now and returns the change set.
func (c *Client) WorkspaceCollect() (api.ChangeSet, error) {
	var out api.ChangeSet
	return out, c.wsDo(http.MethodPost, routeWsCollect, nil, nil, &out)
}

// WorkspaceDiff returns one file's old and new text.
func (c *Client) WorkspaceDiff(n int, path string) (api.FileDiff, error) {
	var out api.FileDiff
	return out, c.wsDo(http.MethodGet, routeWsDiff, url.Values{"n": {strconv.Itoa(n)}, "path": {path}}, nil, &out)
}

// WorkspaceFile returns one side of a file and the type to serve it as.
func (c *Client) WorkspaceFile(n int, path, side string) ([]byte, string, error) {
	q := url.Values{"n": {strconv.Itoa(n)}, "path": {path}, "side": {side}}
	resp, err := c.http.Get("http://supervisor" + routeWsFile + "?" + q.Encode())
	if err != nil {
		return nil, "", classify(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", wsReadError(resp)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, workspace.MaxFileBytes+1))
	return b, resp.Header.Get("Content-Type"), err
}

// WorkspaceApply writes change set n into the project folder.
func (c *Client) WorkspaceApply(n int, req api.ApplyRequest) (api.ApplyResult, error) {
	var out api.ApplyResult
	return out, c.wsDo(http.MethodPost, routeWsApply, url.Values{"n": {strconv.Itoa(n)}}, req, &out)
}

// WorkspaceDiscard drops change set n.
func (c *Client) WorkspaceDiscard(n int) (api.Discarded, error) {
	var out api.Discarded
	return out, c.wsDo(http.MethodPost, routeWsDiscard, url.Values{"n": {strconv.Itoa(n)}}, nil, &out)
}

func (c *Client) wsDo(method, route string, q url.Values, in, out any) error {
	address := "http://supervisor" + route
	if q != nil {
		address += "?" + q.Encode()
	}
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, address, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return classify(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return wsReadError(resp)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(out)
}

func wsReadError(resp *http.Response) error {
	var body api.ErrorBody
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err := json.Unmarshal(b, &body); err != nil || body.Error == nil {
		return &api.Error{Status: http.StatusBadGateway, Code: api.CodeInternal, Message: "unexpected answer from the supervisor: " + resp.Status}
	}
	body.Error.Status = resp.StatusCode
	return body.Error
}
