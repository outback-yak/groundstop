package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/outback-yak/groundstop/internal/modelcatalog"
	"github.com/outback-yak/groundstop/internal/modelrunner"
	"github.com/outback-yak/groundstop/internal/provider"
	"github.com/outback-yak/groundstop/internal/sandboxfile"
	"github.com/outback-yak/groundstop/internal/statedir"
	"github.com/outback-yak/groundstop/internal/store"
	"github.com/outback-yak/groundstop/internal/supervisor"
)

// Names made by the sandbox's own model (SPEC 8.1). The daemon asks the
// model the sandbox uses for a short title of the user's text, once, on the
// host: the guest cannot make, read or answer the call, and nothing the
// guest wrote is in it. The default name stays when there is no model to
// ask, no room on its server, or no usable answer.

const (
	namingTimeout   = 30 * time.Second
	namingMaxTokens = 32
	namingMaxText   = 2000
	namingMaxName   = 60
	namingMaxAnswer = 64 << 10

	// namingInstruction is the call's fixed instruction.
	namingInstruction = "You name a session in which a coding agent works on a task. " +
		"Reply with a short title for the task below: two to five words, in the language of the task, " +
		"with no quotes and no full stop. Reply with the title and nothing else."
)

// namingClient makes the call. It follows no redirect: the provider's
// address is the one place the user's text goes.
var namingClient = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// generateName asks the sandbox's model for a name and gives it to the
// sandbox, unless the user renamed it in the meantime. text is the task or
// the user's first message.
func (d *Daemon) generateName(id, text string) {
	ctx, cancel := context.WithTimeout(context.Background(), namingTimeout)
	defer cancel()
	dir := d.layout.Sandbox(id)
	spec, err := store.ReadSpec(dir)
	if err != nil || spec == nil {
		return
	}
	p, why := d.namingProvider(spec)
	if p == nil {
		d.log.Info("the model does not name this sandbox", "sandbox", id, "why", why)
		return
	}
	// Naming never starts a model server, and never takes a slot that
	// holds another sandbox's conversation.
	if !modelrunner.Answers(ctx, p.BaseURL) {
		d.log.Info("the model does not name this sandbox", "sandbox", id, "why", "its model server is not answering")
		return
	}
	slot, ok, why := modelrunner.FreeSlot(ctx, p.BaseURL)
	if !ok {
		d.log.Info("the model does not name this sandbox", "sandbox", id, "why", why)
		return
	}

	sent := namingText(d.projectFolder(spec), text)
	started := time.Now()
	answer, err := askForName(ctx, p, sent, slot)
	call := map[string]any{
		"by": "host", "purpose": "naming", "provider": p.Name, "model": p.Model,
		"sent": sent, "ms": time.Since(started).Milliseconds(),
	}
	name := ""
	if err != nil {
		call["error"] = err.Error()
	} else {
		call["answer"] = clipText(answer, 300)
		if name = cleanName(answer); name == "" {
			call["error"] = "the answer is not a name"
		}
	}

	d.nameMu.Lock()
	defer d.nameMu.Unlock()
	n, err := store.ReadName(dir)
	if err != nil {
		return // the sandbox is gone
	}
	if name != "" && n.Source != store.NameFromDefault {
		call["error"] = "the sandbox was renamed while the model answered"
		name = ""
	}
	if name == "" {
		d.recordNamed(id, store.Name{}, call)
		return
	}
	n.Name, n.Source, n.Set = d.uniqueName(id, name), store.NameFromGenerated, store.Now()
	if err := store.WriteName(dir, n); err != nil {
		d.log.Warn("keep a sandbox's generated name", "sandbox", id, "err", err)
		d.recordNamed(id, store.Name{}, call)
		return
	}
	d.recordNamed(id, n, call)
}

// namingProvider is the sandbox's own provider, chosen as its supervisor
// chooses it, or nil and why there is none to ask.
func (d *Daemon) namingProvider(spec *sandboxfile.File) (*provider.Provider, string) {
	list, err := provider.All(d.layout.ConfigFile())
	if err != nil {
		return nil, err.Error()
	}
	p, why := supervisor.ChooseProvider(list, spec.Model.Provider, supervisor.Serving(list, d.models.Running))
	switch {
	case p == nil:
		return nil, why
	case p.Remote:
		return nil, "its provider is remote, and sandboxes use only local providers"
	case p.Model == "":
		return nil, "its provider does not say which model to ask for"
	}
	return p, ""
}

// projectFolder is the name of the sandbox's project folder, or "" for a
// sandbox that started in a new, empty one.
func (d *Daemon) projectFolder(spec *sandboxfile.File) string {
	src := spec.Workspace.Source
	if src == "" {
		return ""
	}
	if rel, err := filepath.Rel(d.layout.Scratch(), src); err == nil && !strings.HasPrefix(rel, "..") {
		return ""
	}
	return filepath.Base(src)
}

// namingText is what the call carries of the user's: the project folder's
// name and the first characters of the task or message.
func namingText(folder, text string) string {
	text = strings.TrimSpace(text)
	if utf8.RuneCountInString(text) > namingMaxText {
		text = string([]rune(text)[:namingMaxText])
	}
	if folder == "" {
		return "Task:\n" + text
	}
	return "Project folder: " + folder + "\n\nTask:\n" + text
}

// askForName makes the one call and returns the model's answer.
func askForName(ctx context.Context, p *provider.Provider, sent string, slot int) (string, error) {
	body := map[string]any{
		"model": p.Model,
		"messages": []map[string]string{
			{"role": "system", "content": namingInstruction},
			{"role": "user", "content": sent},
		},
		"max_tokens":  namingMaxTokens,
		"temperature": 0.3,
		"stream":      false,
	}
	entry, ok := modelcatalog.Lookup(p.Model)
	if !ok {
		entry = modelcatalog.Default()
	}
	for k, v := range entry.ThinkingOff() {
		body[k] = v
	}
	if slot >= 0 {
		body["id_slot"] = slot
	}
	data, err := json.Marshal(body)
	if err != nil {
		return "", err
	}
	base := strings.TrimSuffix(strings.TrimSuffix(strings.TrimRight(p.BaseURL, "/"), "/v1"), "/")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/chat/completions", bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := namingClient.Do(req)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "", fmt.Errorf("the model did not answer within %v", namingTimeout)
		}
		return "", errors.New("the model server could not be reached")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("the model server answered HTTP %d", resp.StatusCode)
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, namingMaxAnswer)).Decode(&out); err != nil || len(out.Choices) == 0 {
		return "", errors.New("the model server's answer could not be read")
	}
	if out.Choices[0].FinishReason == "length" {
		return "", fmt.Errorf("the answer did not end within %d tokens", namingMaxTokens)
	}
	return out.Choices[0].Message.Content, nil
}

var (
	hexOnly     = regexp.MustCompile(`^[0-9A-Fa-f]+$`)
	titleMarker = regexp.MustCompile(`(?i)^(title|name)\s*:\s*`)
)

// cleanName makes a name of the model's answer: its first line, without
// quotes, a label or a final full stop, cut at a word to 60 characters, and
// checked as a sandbox file's name is. It returns "" for an answer that is
// no name, or that could be read as the beginning of an identifier.
func cleanName(answer string) string {
	line := ""
	for _, l := range strings.Split(answer, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			line = l
			break
		}
	}
	const marks = "\"'`*_#“”‘’«»"
	line = strings.Trim(line, marks+" ")
	line = titleMarker.ReplaceAllString(line, "")
	line = strings.TrimRight(strings.Trim(line, marks+" "), ".。 ")
	line = strings.Join(strings.FieldsFunc(line, unicode.IsSpace), " ")
	if utf8.RuneCountInString(line) > namingMaxName {
		r := []rune(line)[:namingMaxName+1]
		if cut := strings.LastIndex(string(r), " "); cut > 0 {
			line = string(r)[:cut]
		} else {
			line = string(r[:namingMaxName])
		}
		line = strings.TrimRight(line, " ,;:-")
	}
	if line == "" || hexOnly.MatchString(line) || sandboxfile.CheckName(line) != nil {
		return ""
	}
	return line
}

// uniqueName appends " 2", " 3" and so on to a generated name that another
// sandbox has.
func (d *Daemon) uniqueName(id, name string) string {
	taken := map[string]bool{}
	entries, _ := os.ReadDir(d.layout.Sandboxes())
	for _, e := range entries {
		other := e.Name()
		if other == id || !e.IsDir() || !statedir.ValidID(other) {
			continue
		}
		dir := d.layout.Sandbox(other)
		spec, _ := store.ReadSpec(dir)
		if n, _ := sandboxName(dir, spec); n != "" {
			taken[strings.ToLower(n)] = true
		}
	}
	out := name
	for i := 2; taken[strings.ToLower(out)]; i++ {
		out = name + " " + strconv.Itoa(i)
	}
	return out
}
