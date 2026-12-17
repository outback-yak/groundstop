package client

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/version"
)

// The host's routes (docs/API.md, "Providers and the host").

// DownloadProvider starts, or resumes, the download of a local provider's
// model files. It returns at once.
func (c *Client) DownloadProvider(ctx context.Context, name, hfToken string) (api.Provider, error) {
	var p api.Provider
	return p, c.do(ctx, http.MethodPost, providerPath(name)+"/download", downloadRequest(hfToken), &p)
}

// CancelDownload stops a provider's download. What was downloaded is kept.
func (c *Client) CancelDownload(ctx context.Context, name string) (api.Provider, error) {
	var p api.Provider
	return p, c.do(ctx, http.MethodPost, providerPath(name)+"/download/cancel", nil, &p)
}

// Overview returns everything the web app's overview page shows.
func (c *Client) Overview(ctx context.Context) (api.Overview, error) {
	var o api.Overview
	return o, c.do(ctx, http.MethodGet, "/"+version.API+"/overview", nil, &o)
}

// Doctor runs the daemon's checks and lists the leftovers of earlier runs.
func (c *Client) Doctor(ctx context.Context) (api.Doctor, error) {
	var d api.Doctor
	return d, c.do(ctx, http.MethodGet, "/"+version.API+"/doctor", nil, &d)
}

// RemoveLeftover removes one leftover the doctor listed.
func (c *Client) RemoveLeftover(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/"+version.API+"/leftovers/"+url.PathEscape(id), nil, nil)
}

// ChooseFolder shows the system's folder dialog on the daemon's computer.
// It returns the chosen folder, or "" when the user cancelled.
func (c *Client) ChooseFolder(ctx context.Context, start string) (string, error) {
	b, err := json.Marshal(api.ChooseFolderRequest{Start: start})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/"+version.API+"/host/choose-folder", bytes.NewReader(b))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return "", classify(err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode >= 400:
		return "", readError(resp)
	case resp.StatusCode == http.StatusNoContent:
		return "", nil
	}
	var chosen api.ChosenFolder
	return chosen.Path, json.NewDecoder(resp.Body).Decode(&chosen)
}
