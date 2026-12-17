package client

import (
	"context"
	"net/http"

	"github.com/outback-yak/groundstop/internal/api"
)

// HostSettings reads the settings of config.toml that the web app offers.
func (c *Client) HostSettings(ctx context.Context) (api.HostSettings, error) {
	var out api.HostSettings
	return out, c.do(ctx, http.MethodGet, "/v1/host/settings", nil, &out)
}

// SetHostSettings changes the settings it names and returns them all.
func (c *Client) SetHostSettings(ctx context.Context, in api.HostSettings) (api.HostSettings, error) {
	var out api.HostSettings
	return out, c.do(ctx, http.MethodPut, "/v1/host/settings", in, &out)
}
