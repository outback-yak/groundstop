package client

import (
	"context"
	"net/http"

	"github.com/outback-yak/groundstop/internal/onboard"
	"github.com/outback-yak/groundstop/internal/version"
)

// Onboarding returns where this computer stands before its first sandbox:
// the steps of "groundstop setup", and which model suits it.
func (c *Client) Onboarding(ctx context.Context) (onboard.Report, error) {
	var r onboard.Report
	return r, c.do(ctx, http.MethodGet, "/"+version.API+"/onboarding", nil, &r)
}
