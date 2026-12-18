package modelrunner

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/outback-yak/groundstop/internal/modelcatalog"
)

// maxDescribeBytes bounds what is read of a server's description.
const maxDescribeBytes = 1 << 20

// Describe asks a model server on this computer what the model catalog
// cannot know: the context it was started with, the request field in
// which it takes a thinking budget, and whether it was started without the
// model's vision tower. Servers differ in these, and the same model is
// served by more than one of them:
//
//   - Splash names itself as the owner of its models, says their context
//     in context_length, and reads thinking_token_budget;
//   - llama.cpp's llama-server says the context of a slot in /props, and
//     there whether it reads images, and reads thinking_budget_tokens.
//
// What a server does not say stays zero, and the caller keeps the
// catalog's figures. The caller must never use it on a remote provider.
func Describe(ctx context.Context, baseURL, model string) modelcatalog.Server {
	base := strings.TrimSuffix(strings.TrimSuffix(strings.TrimRight(baseURL, "/"), "/v1"), "/")
	var out modelcatalog.Server

	var list struct {
		Data []struct {
			ID            string `json:"id"`
			OwnedBy       string `json:"owned_by"`
			ContextLength int    `json:"context_length"`
			MaxModelLen   int    `json:"max_model_len"`
		} `json:"data"`
	}
	if !getJSON(ctx, base+"/v1/models", &list) || len(list.Data) == 0 {
		return out
	}
	entry := list.Data[0]
	for _, m := range list.Data {
		if strings.EqualFold(m.ID, model) {
			entry = m
			break
		}
	}
	out.ContextWindow = entry.ContextLength
	if out.ContextWindow == 0 {
		out.ContextWindow = entry.MaxModelLen
	}
	if strings.EqualFold(entry.OwnedBy, "splash") {
		out.BudgetField = "thinking_token_budget"
		return out
	}

	// llama-server: the context of one slot, which is what a conversation gets.
	var props struct {
		Settings struct {
			NCtx int `json:"n_ctx"`
		} `json:"default_generation_settings"`
		Modalities *struct {
			Vision bool `json:"vision"`
		} `json:"modalities"`
	}
	if getJSON(ctx, base+"/props", &props) && props.Settings.NCtx > 0 {
		out.ContextWindow = props.Settings.NCtx
		out.BudgetField = "thinking_budget_tokens"
		// A recipe may serve a model that reads images without its vision
		// tower, to save memory. The agent must not be told otherwise.
		out.TextOnly = props.Modalities != nil && !props.Modalities.Vision
	}
	return out
}

func getJSON(ctx context.Context, url string, into any) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return false
	}
	resp, err := probeClient.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	return json.NewDecoder(io.LimitReader(resp.Body, maxDescribeBytes)).Decode(into) == nil
}
