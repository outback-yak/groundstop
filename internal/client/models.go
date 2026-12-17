package client

import (
	"context"
	"net/http"
	"net/url"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/version"
)

// Models (docs/MODELS.md).

// Models lists the model recipes, the runtimes and what is known about each.
func (c *Client) Models(ctx context.Context) (api.ModelList, error) {
	var l api.ModelList
	return l, c.do(ctx, http.MethodGet, "/"+version.API+"/models", nil, &l)
}

// Model returns one model in detail.
func (c *Client) Model(ctx context.Context, id string) (api.Model, error) {
	var m api.Model
	return m, c.do(ctx, http.MethodGet, modelPath(id), nil, &m)
}

// PullModel starts, or resumes, the download of a model's files and its
// runtime. It returns at once; the provider's download says how far it is.
func (c *Client) PullModel(ctx context.Context, id, hfToken string) (api.Provider, error) {
	var p api.Provider
	return p, c.do(ctx, http.MethodPost, modelPath(id)+"/pull", downloadRequest(hfToken), &p)
}

// downloadRequest is the body of a request to download: nothing, or the
// token for Hugging Face.
func downloadRequest(hfToken string) any {
	if hfToken == "" {
		return nil
	}
	return api.DownloadRequest{HFToken: hfToken}
}

// RemoveModel removes a user's recipe, and with files its files.
func (c *Client) RemoveModel(ctx context.Context, id string, files bool) (map[string]any, error) {
	out := map[string]any{}
	path := modelPath(id)
	if files {
		path += "?files=true"
	}
	return out, c.do(ctx, http.MethodDelete, path, nil, &out)
}

func modelPath(id string) string {
	return "/" + version.API + "/models/" + url.PathEscape(id)
}
