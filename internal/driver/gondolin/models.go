package gondolin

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
	"github.com/outback-yak/groundstop/internal/piext"
)

// agentEnv is the environment pi starts with: what the sandbox file asks for
// (agent.env), under the driver's own settings, which win. GROUNDSTOP_KIT,
// the toggles of Groundstop's kit (package piext), is the one name of the
// driver's that a sandbox file may set: "off", or a JSON object such as
// {"loopGuard":false}. Without it every guard is on.
func agentEnv(asked map[string]string) []string {
	// The guest's clock reads like the Mac's, so times the agent sees and
	// writes match the user's. A sandbox file can still set TZ.
	env := map[string]string{"GROUNDSTOP_KIT": "{}", "TZ": posixTZ(time.Now())}
	for k, v := range asked {
		env[k] = v
	}
	for k, v := range map[string]string{
		"HOME": "/root", "PI_OFFLINE": "1",
		"PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD": "1", "PUPPETEER_SKIP_DOWNLOAD": "true",
		"PUPPETEER_EXECUTABLE_PATH": "/usr/bin/chromium", "CHROME_PATH": "/usr/bin/chromium",
	} {
		env[k] = v
	}
	names := make([]string, 0, len(env))
	for k := range env {
		names = append(names, k)
	}
	sort.Strings(names)
	out := make([]string, 0, len(names))
	for _, k := range names {
		out = append(out, k+"="+env[k])
	}
	return out
}

// posixTZ is the host's time zone at t as a POSIX TZ string, such as
// <AEDT>-11 or <+0545>-5:45: the guest has no zone database, and musl and
// Node read this form without one (Node only whole hours). It is the
// offset in force at t; a change to or from summer time while a sandbox
// runs is not followed.
func posixTZ(t time.Time) string {
	name, off := t.Zone()
	ok := len(name) >= 3 && len(name) <= 10
	for _, c := range name {
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '+' || c == '-') {
			ok = false
		}
	}
	sign := "-" // POSIX counts west of Greenwich as positive
	if off < 0 {
		sign, off = "", -off
	}
	h, m := off/3600, off%3600/60
	if !ok {
		name = fmt.Sprintf("%s%02d%02d", map[string]string{"-": "+", "": "-"}[sign], h, m)
	}
	if m != 0 {
		return fmt.Sprintf("<%s>%s%d:%02d", name, sign, h, m)
	}
	return fmt.Sprintf("<%s>%s%d", name, sign, h)
}

// extFiles are Groundstop's extensions of the agent, as gondolind serves
// them to the guest.
func extFiles() map[string]any {
	out := map[string]any{}
	for name, data := range piext.Files() {
		out[name] = data
	}
	return out
}

// guestModels returns the two files the guest's pi is configured with: its
// list of models, which holds the sandbox's one model under the provider
// "sandbox", and its settings.
//
// What is said about the model comes from Groundstop's catalog and from the
// model server itself, which is asked how much context it was started with
// and in which field it takes a thinking budget. A model list in pi's own
// format that host configuration names (gondolin.pi_models) is asked first.
func (m *machine) guestModels(ctx context.Context) (models, settings string, err error) {
	id := m.cfg.Model.ID
	entry, known := modelcatalog.Lookup(id)
	if !known {
		entry = modelcatalog.Default()
	}
	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	server := modelrunner.Describe(probeCtx, fmt.Sprintf("http://%s:%d", m.cfg.Model.Host, m.cfg.Model.Port), id)
	cancel()

	model := entry.PiModel(id, server)
	if path := m.drv.cfg.PiModels; path != "" {
		found, err := hostModel(path, id)
		if err != nil {
			return "", "", err
		}
		if found != nil {
			model = withServer(found, server)
		}
	}
	b, err := json.Marshal(map[string]any{"providers": map[string]any{"sandbox": map[string]any{
		"api": "openai-completions", "baseUrl": "http://" + modelHost + "/v1", "apiKey": "sandbox-placeholder",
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
