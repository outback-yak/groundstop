package client

import (
	"context"
	"net/http"

	"github.com/outback-yak/groundstop/internal/api"
)

// Rename gives a sandbox a name of the user's own (SPEC 8.1).
func (c *Client) Rename(ctx context.Context, id, name string) (api.Sandbox, error) {
	var sb api.Sandbox
	return sb, c.do(ctx, http.MethodPost, sandboxPath(id)+"/name", api.NameRequest{Name: name}, &sb)
}
