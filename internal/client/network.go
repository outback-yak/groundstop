package client

import (
	"context"
	"net/http"
	"net/url"
	"strconv"

	"github.com/outback-yak/groundstop/internal/api"
)

// Network returns a sandbox's network policy, its counts and its busiest
// hosts.
func (c *Client) Network(ctx context.Context, id string) (api.Network, error) {
	var n api.Network
	return n, c.do(ctx, http.MethodGet, sandboxPath(id)+"/network", nil, &n)
}

// SetNetwork changes a sandbox's network policy and returns the sandbox
// afterwards.
func (c *Client) SetNetwork(ctx context.Context, id string, req api.NetworkRequest) (api.Sandbox, error) {
	var sb api.Sandbox
	return sb, c.do(ctx, http.MethodPost, sandboxPath(id)+"/network", req, &sb)
}

// RequestsQuery picks a page of the network record. Zero values mean no
// filter and the newest page.
type RequestsQuery struct {
	// Outcome is "allow", "deny" or empty for both.
	Outcome string
	Host    string
	// Model includes model calls.
	Model  bool
	Before uint64
	Limit  int
}

// Requests returns one page of a sandbox's network record, newest first.
func (c *Client) Requests(ctx context.Context, id string, q RequestsQuery) (api.NetRequests, error) {
	v := url.Values{}
	if q.Outcome != "" {
		v.Set("outcome", q.Outcome)
	}
	if q.Host != "" {
		v.Set("host", q.Host)
	}
	if q.Model {
		v.Set("model", "true")
	}
	if q.Before != 0 {
		v.Set("before", strconv.FormatUint(q.Before, 10))
	}
	if q.Limit != 0 {
		v.Set("limit", strconv.Itoa(q.Limit))
	}
	path := sandboxPath(id) + "/requests"
	if len(v) > 0 {
		path += "?" + v.Encode()
	}
	var page api.NetRequests
	return page, c.do(ctx, http.MethodGet, path, nil, &page)
}
