// Package piconfig writes the two files pi is configured with when
// Groundstop starts it: its list of models, which holds the sandbox's one
// model under the provider "sandbox", and its settings. Both drivers use it:
// the virtual machine driver writes them into the guest, and the host driver
// into the sandbox's folder on this computer.
package piconfig

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"time"

	"github.com/outback-yak/groundstop/internal/modelcatalog"
	"github.com/outback-yak/groundstop/internal/modelrunner"
)

// Provider is the name the model is listed under in pi's model list.
const Provider = "sandbox"

// Files returns pi's model list and settings for the model id served at
// server (such as http://127.0.0.1:8080), which pi reaches at baseURL (the
// address pi calls, ending in /v1: the gateway's name in a guest, the server
// itself on the host).
//
// What is said about the model comes from Groundstop's catalog and from the
// model server itself, which is asked how much context it was started with
// and in which field it takes a thinking budget. A model list in pi's own
// format at piModels, when it is not empty, is asked first.
func Files(ctx context.Context, id, server, baseURL, piModels string) (models, settings string, err error) {
	entry, known := modelcatalog.Lookup(id)
	if !known {
		entry = modelcatalog.Default()
	}
	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	described := modelrunner.Describe(probeCtx, server, id)
	cancel()

	model := entry.PiModel(id, described)
	if piModels != "" {
		found, err := hostModel(piModels, id)
		if err != nil {
			return "", "", err
		}
		if found != nil {
			model = withServer(found, described)
		}
	}
	b, err := json.Marshal(map[string]any{"providers": map[string]any{Provider: map[string]any{
		"api": "openai-completions", "baseUrl": baseURL, "apiKey": "sandbox-placeholder",
		"models": []any{model},
	}}})
	if err != nil {
		return "", "", err
	}
	set := map[string]any{"enableInstallTelemetry": false, "quietStartup": true}
	for k, v := range entry.PiSettings() {
		set[k] = v
	}
	sb, err := json.Marshal(set)
	return string(b), string(sb), err
}

// withServer fits a model entry in pi's format to the server that answers:
// the server's context when it is the smaller one, no images when the
// server reads none, and its budget field where the entry names one.
func withServer(model map[string]any, s modelcatalog.Server) map[string]any {
	if window, ok := model["contextWindow"].(float64); ok && s.ContextWindow > 0 && float64(s.ContextWindow) < window {
		model["contextWindow"] = s.ContextWindow
	}
	if input, ok := model["input"].([]any); ok && s.TextOnly {
		kept := make([]any, 0, len(input))
		for _, kind := range input {
			if kind != "image" {
				kept = append(kept, kind)
			}
		}
		model["input"] = kept
	}
	if compat, ok := model["compat"].(map[string]any); ok && s.BudgetField != "" {
		if _, names := compat["thinkingTokenBudgetField"]; names {
			compat["thinkingTokenBudgetField"] = s.BudgetField
		}
	}
	return model
}

// hostModel finds a model in a list of pi's format. A model that more than
// one provider lists is taken from the first provider by name, so that the
// answer is the same every time.
func hostModel(path, id string) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var file struct {
		Providers map[string]struct {
			Models []map[string]any `json:"models"`
		} `json:"providers"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	names := make([]string, 0, len(file.Providers))
	for name := range file.Providers {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		for _, model := range file.Providers[name].Models {
			if model["id"] == id {
				return model, nil
			}
		}
	}
	return nil, nil
}
