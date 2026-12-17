// Package provider is the host's list of model providers (SPEC section 8).
//
// A provider is a model endpoint: a model server on this computer, which
// Groundstop can start and stop if the provider says how (package
// modelrunner), or a remote service. Providers are host configuration. They
// live in the [providers] table of config.toml, which the user may also edit
// by hand, so adding and removing one changes only that provider's lines and
// leaves the rest of the file as it was written.
//
// A provider never holds a secret, only a reference to where the host keeps
// one. Secrets are read when a model call is made, and never appear in a
// guest, a sandbox file, an event or a log.
package provider

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/BurntSushi/toml"

	"github.com/outback-yak/groundstop/internal/hostconfig"
)

// KindOpenAIChat is the one kind of provider this version knows: an
// endpoint that speaks the OpenAI chat completions API.
const KindOpenAIChat = "openai-chat"

// Provider is one model endpoint.
type Provider struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	// Label and Note are for people: a short name for the model and its
	// runtime, such as "Qwen4-35B-A3B on Splash", and a sentence about it.
	// They change nothing about how the provider is used.
	Label string `json:"label,omitempty"`
	Note  string `json:"note,omitempty"`
	// BaseURL is where the endpoint is reached from the host.
	BaseURL string `json:"base_url"`
	// Remote says that a call sends the conversation off this computer.
	Remote bool `json:"remote"`
	// Model, when set, replaces the model a guest asks for.
	Model string `json:"model,omitempty"`
	// Secret refers to the provider's secret: "env:NAME" or
	// "keychain:service/account". It is never the secret itself.
	Secret string `json:"secret,omitempty"`
	// ExtraFields are request fields passed through beyond the kind's own.
	ExtraFields []string `json:"extra_fields,omitempty"`
	// Command starts the provider's model server on this computer: a
	// program by its absolute path, then its arguments. A provider without
	// one is not started or stopped by Groundstop.
	Command []string `json:"command,omitempty"`
	// Files are the model's files on this computer, by absolute path. When
	// they are named, Groundstop can say whether the model is installed and
	// measure a download's progress by their size on disk.
	Files []string `json:"files,omitempty"`
	// Download fetches the model's files: a program by its absolute path,
	// then its arguments. It must be safe to run again, resuming what an
	// earlier run left. In JSON it is "download_command", because the API's
	// provider object uses "download" for the download's progress.
	Download []string `json:"download_command,omitempty"`
	// DownloadBytes is the size of Files once downloaded, for showing
	// progress. MemoryBytes is what the model needs in memory when served.
	DownloadBytes int64 `json:"download_bytes,omitempty"`
	MemoryBytes   int64 `json:"memory_bytes,omitempty"`
	// Recipe names the model recipe the provider is made from (package
	// recipe). In config.toml a provider may be only a recipe, with a
	// label or note of its own; its command, files and download then come
	// from the recipe.
	Recipe string `json:"recipe,omitempty"`
	// Problem says why a provider made from a recipe cannot start, such as
	// a runtime that is not installed. It is not part of config.toml.
	Problem string `json:"problem,omitempty"`
	// Default says that config.toml's [models] table names this local
	// provider as the one a sandbox uses when it names none (SPEC 8.1).
	// All sets it; it is not part of a provider's own table.
	Default bool `json:"default,omitempty"`
}

// Startable reports whether Groundstop can start this provider's server.
func (p Provider) Startable() bool { return len(p.Command) > 0 }

// Downloadable reports whether Groundstop can download this provider's
// model files.
func (p Provider) Downloadable() bool { return len(p.Download) > 0 }

// Limits of the model file settings. A size above maxSize is a typing
// mistake, not a model.
const (
	maxFiles = 64
	maxSize  = 1 << 50 // 1 PiB
	maxLabel = 80
	maxNote  = 400
)

var (
	nameShape   = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
	secretShape = regexp.MustCompile(`^(env:[A-Za-z_][A-Za-z0-9_]*|keychain:[^\s:]+/[^\s:]+)$`)
)

// ValidName reports whether s has the shape of a provider name. A name
// that arrives from outside is checked with it before it is used in a path.
func ValidName(s string) bool { return nameShape.MatchString(s) }

// OnThisComputer checks a base URL and reports whether it names this
// computer by a loopback address. A provider anywhere else is remote.
func OnThisComputer(baseURL string) (bool, error) { return onThisComputer(baseURL) }

// Validate checks a provider, and that it says the truth about where it is.
func (p Provider) Validate() error {
	if !nameShape.MatchString(p.Name) {
		return fmt.Errorf("a provider name is 1 to 32 lower-case letters, digits, - or _, starting with a letter or digit; got %q", p.Name)
	}
	if p.Kind != KindOpenAIChat {
		return fmt.Errorf("kind must be %q, the one kind this version knows; got %q", KindOpenAIChat, p.Kind)
	}
	if p.Recipe != "" && p.BaseURL == "" && len(p.Command) == 0 {
		// Everything else comes from the recipe, which package recipe
		// checks.
		if !nameShape.MatchString(p.Recipe) {
			return fmt.Errorf("recipe %q is not a model name", p.Recipe)
		}
		return nil
	}
	local, err := onThisComputer(p.BaseURL)
	if err != nil {
		return err
	}
	// "remote" decides whether using the provider needs the user's
	// acceptance (SPEC 4.1), so it is never taken on trust.
	if !local && !p.Remote {
		return fmt.Errorf("base_url %q is not on this computer, so the provider must say remote = true", p.BaseURL)
	}
	if p.Secret != "" && !secretShape.MatchString(p.Secret) {
		return errors.New(`secret must refer to a secret, as "env:NAME" or "keychain:service/account"; it is never the secret itself`)
	}
	if len(p.Label) > maxLabel || len(p.Note) > maxNote {
		return fmt.Errorf("a label is at most %d bytes and a note at most %d", maxLabel, maxNote)
	}
	all := append(append(append([]string{p.Model, p.Label, p.Note}, p.ExtraFields...), p.Command...), p.Download...)
	for _, s := range append(all, p.Files...) {
		if strings.IndexFunc(s, unicode.IsControl) >= 0 {
			return errors.New("a provider's settings must not contain control characters")
		}
	}
	if p.Startable() {
		if p.Remote {
			return errors.New("a remote provider cannot have a command: Groundstop starts model servers on this computer only")
		}
		if !filepath.IsAbs(p.Command[0]) {
			return fmt.Errorf("command must begin with the absolute path of a program; got %q", p.Command[0])
		}
	}
	return p.validateModelFiles()
}

// validateModelFiles checks the settings about the model's files.
func (p Provider) validateModelFiles() error {
	if p.Remote && (len(p.Files) > 0 || p.Downloadable() || p.DownloadBytes != 0 || p.MemoryBytes != 0) {
		return errors.New("a remote provider cannot have files, download, download_bytes or memory_bytes: they describe a model on this computer")
	}
	if len(p.Files) > maxFiles {
		return fmt.Errorf("files names %d files; at most %d are allowed", len(p.Files), maxFiles)
	}
	seen := map[string]bool{}
	for _, f := range p.Files {
		if !filepath.IsAbs(f) || filepath.Clean(f) != f {
			return fmt.Errorf("each of files must be a clean absolute path, such as /models/model.gguf; got %q", f)
		}
		if seen[f] {
			return fmt.Errorf("files names %q twice", f)
		}
		seen[f] = true
	}
	if p.Downloadable() {
		if !filepath.IsAbs(p.Download[0]) {
			return fmt.Errorf("download must begin with the absolute path of a program; got %q", p.Download[0])
		}
		if len(p.Files) == 0 {
			return errors.New("a provider with download must also name its files, so Groundstop can tell how far the download is and when it is done")
		}
	}
	for _, v := range []struct {
		name string
		n    int64
	}{{"download_bytes", p.DownloadBytes}, {"memory_bytes", p.MemoryBytes}} {
		if v.n < 0 || v.n > maxSize {
			return fmt.Errorf("%s must be a number of bytes from 0 to %d; got %d", v.name, int64(maxSize), v.n)
		}
	}
	return nil
}

// onThisComputer checks a base URL and reports whether it names this
// computer by a loopback address.
func onThisComputer(raw string) (bool, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return false, fmt.Errorf("base_url must be an http or https address; got %q", raw)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return false, errors.New("base_url must not carry a user name, a query or a fragment")
	}
	host := u.Hostname()
	if host == "localhost" {
		return true, nil
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback(), nil
}

// maxBytes is the largest config.toml this package reads.
const maxBytes = 1 << 20

// Source, when set, is what All reads the host's providers with: package
// recipe sets it so that models the user manages with "groundstop model"
// are providers too.
var Source func(path string) ([]Provider, error)

// All returns every provider of the host: the ones the configuration at
// path names and, once package recipe is installed, one for each model
// recipe. Everything that uses providers reads them with All; Load reads
// only the configuration file, for changing it.
func All(path string) ([]Provider, error) {
	read := Load
	if Source != nil {
		read = Source
	}
	list, err := read(path)
	if err != nil {
		return list, err
	}
	// A configuration that does not read has its error reported where
	// it is loaded for itself; here it only means no default.
	if cfg, err := hostconfig.Load(path); err == nil && cfg.Models.Default != "" {
		for i := range list {
			list[i].Default = list[i].Name == cfg.Models.Default && !list[i].Remote
		}
	}
	return list, nil
}

// Default returns the default provider of a list, if it has one.
func Default(list []Provider) (Provider, bool) {
	for _, p := range list {
		if p.Default {
			return p, true
		}
	}
	return Provider{}, false
}

// Load reads the providers of the configuration at path, sorted by name. A
// missing file, or one without providers, means none.
func Load(path string) ([]Provider, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out, err := parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return out, nil
}

func parse(data []byte) ([]Provider, error) {
	if len(data) > maxBytes {
		return nil, fmt.Errorf("larger than %d bytes", maxBytes)
	}
	var file struct {
		Providers map[string]toml.Primitive `toml:"providers"`
	}
	meta, err := toml.Decode(string(data), &file)
	if err != nil {
		return nil, err
	}
	out := make([]Provider, 0, len(file.Providers))
	for name, raw := range file.Providers {
		var entry struct {
			Kind        string   `toml:"kind"`
			Label       string   `toml:"label"`
			Note        string   `toml:"note"`
			BaseURL     string   `toml:"base_url"`
			Remote      bool     `toml:"remote"`
			Model       string   `toml:"model"`
			Secret      string   `toml:"secret"`
			ExtraFields []string `toml:"extra_fields"`
			Command     []string `toml:"command"`
			Files       []string `toml:"files"`
			Download    []string `toml:"download"`
			DownloadB   int64    `toml:"download_bytes"`
			MemoryB     int64    `toml:"memory_bytes"`
			Recipe      string   `toml:"recipe"`
		}
		if err := meta.PrimitiveDecode(raw, &entry); err != nil {
			return nil, fmt.Errorf("providers.%s: %w", name, err)
		}
		p := Provider{
			Name: name, Kind: entry.Kind, Label: entry.Label, Note: entry.Note, BaseURL: entry.BaseURL, Remote: entry.Remote, Model: entry.Model,
			Secret: entry.Secret, ExtraFields: entry.ExtraFields, Command: entry.Command,
			Files: entry.Files, Download: entry.Download, DownloadBytes: entry.DownloadB, MemoryBytes: entry.MemoryB,
			Recipe: entry.Recipe,
		}
		if p.Recipe != "" && p.Kind == "" {
			p.Kind = KindOpenAIChat
		}
		if err := p.Validate(); err != nil {
			return nil, fmt.Errorf("providers.%s: %w", name, err)
		}
		out = append(out, p)
	}
	// A misspelled setting is an error, not a setting that is silently off.
	for _, key := range meta.Undecoded() {
		if len(key) > 0 && key[0] == "providers" {
			return nil, fmt.Errorf("%s is not a setting this version knows", key)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Find returns the provider with a name.
func Find(list []Provider, name string) (Provider, bool) {
	for _, p := range list {
		if p.Name == name {
			return p, true
		}
	}
	return Provider{}, false
}

// ErrExists and ErrNotFound are what Add and Remove report about a name.
var (
	ErrExists   = errors.New("a provider with this name exists already")
	ErrNotFound = errors.New("no such provider")
)

// Add writes a new provider at the end of the configuration at path.
func Add(path string, p Provider) error {
	if err := p.Validate(); err != nil {
		return err
	}
	release, err := hostconfig.LockEdits(path)
	if err != nil {
		return err
	}
	defer release()
	data, list, err := read(path)
	if err != nil {
		return err
	}
	if _, ok := Find(list, p.Name); ok {
		return ErrExists
	}
	if len(data) > 0 && !strings.HasSuffix(string(data), "\n") {
		data = append(data, '\n')
	}
	if len(data) > 0 {
		data = append(data, '\n')
	}
	return write(path, append(data, encode(p)...))
}

// Remove deletes a provider's table from the configuration at path.
func Remove(path, name string) error {
	release, err := hostconfig.LockEdits(path)
	if err != nil {
		return err
	}
	defer release()
	data, list, err := read(path)
	if err != nil {
		return err
	}
	if _, ok := Find(list, name); !ok {
		return ErrNotFound
	}
	// The table runs from its header to the line before the next header.
	header := regexp.MustCompile(`^\s*\[\s*providers\s*\.\s*"?` + regexp.QuoteMeta(name) + `"?\s*\]\s*(#.*)?$`)
	anyHeader := regexp.MustCompile(`^\s*\[`)
	lines := strings.SplitAfter(string(data), "\n")
	start, end := -1, len(lines)
	for i, line := range lines {
		text := strings.TrimRight(line, "\r\n")
		if start < 0 && header.MatchString(text) {
			start = i
		} else if start >= 0 && anyHeader.MatchString(text) {
			end = i
			break
		}
	}
	if start < 0 {
		return fmt.Errorf("the provider %q is written in a form this command does not edit; remove it from %s by hand", name, path)
	}
	// Comment lines directly above a table's header belong to that table:
	// this one's go with it, and the next one's stay.
	for start > 0 && strings.HasPrefix(strings.TrimSpace(lines[start-1]), "#") {
		start--
	}
	for end > start+1 {
		text := strings.TrimSpace(lines[end-1])
		if text != "" && !strings.HasPrefix(text, "#") {
			break
		}
		end--
	}
	rest := strings.Join(lines[:start], "") + strings.Join(lines[end:], "")
	// Leave no run of blank lines where the table was.
	rest = regexp.MustCompile(`\n{3,}`).ReplaceAllString(rest, "\n\n")
	rest = strings.TrimLeft(rest, "\n")
	if strings.TrimSpace(rest) == "" {
		rest = ""
	} else {
		rest = strings.TrimRight(rest, "\n") + "\n"
	}
	return write(path, []byte(rest))
}

// read returns the configuration as written, and the providers in it.
func read(path string) ([]byte, []Provider, error) {
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, nil, err
	}
	list, err := parse(data)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", path, err)
	}
	return data, list, nil
}

// write replaces the configuration in one step, after checking that what is
// about to be written still reads as a configuration: an edit never leaves
// a file the daemon cannot start with.
func write(path string, data []byte) error {
	if _, err := parse(data); err != nil {
		return fmt.Errorf("the edit would leave %s unreadable, so nothing was changed: %w", path, err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".config-*.toml")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// encode writes a provider as a TOML table.
func encode(p Provider) []byte {
	var b strings.Builder
	fmt.Fprintf(&b, "[providers.%s]\n", p.Name)
	fmt.Fprintf(&b, "kind = %s\n", quote(p.Kind))
	if p.Recipe != "" {
		fmt.Fprintf(&b, "recipe = %s\n", quote(p.Recipe))
	}
	if p.Label != "" {
		fmt.Fprintf(&b, "label = %s\n", quote(p.Label))
	}
	if p.Note != "" {
		fmt.Fprintf(&b, "note = %s\n", quote(p.Note))
	}
	if p.BaseURL != "" {
		fmt.Fprintf(&b, "base_url = %s\n", quote(p.BaseURL))
		fmt.Fprintf(&b, "remote = %t\n", p.Remote)
	}
	if p.Model != "" {
		fmt.Fprintf(&b, "model = %s\n", quote(p.Model))
	}
	if p.Secret != "" {
		fmt.Fprintf(&b, "secret = %s\n", quote(p.Secret))
	}
	if len(p.ExtraFields) > 0 {
		fmt.Fprintf(&b, "extra_fields = %s\n", quoteList(p.ExtraFields))
	}
	if len(p.Command) > 0 {
		fmt.Fprintf(&b, "command = %s\n", quoteList(p.Command))
	}
	if len(p.Files) > 0 {
		fmt.Fprintf(&b, "files = %s\n", quoteList(p.Files))
	}
	if len(p.Download) > 0 {
		fmt.Fprintf(&b, "download = %s\n", quoteList(p.Download))
	}
	if p.DownloadBytes > 0 {
		fmt.Fprintf(&b, "download_bytes = %d\n", p.DownloadBytes)
	}
	if p.MemoryBytes > 0 {
		fmt.Fprintf(&b, "memory_bytes = %d\n", p.MemoryBytes)
	}
	return []byte(b.String())
}

// quote writes a TOML basic string. Validate has refused control
// characters, so only the quote and the backslash need escaping.
func quote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

func quoteList(list []string) string {
	quoted := make([]string, len(list))
	for i, s := range list {
		quoted[i] = quote(s)
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

// File answers questions about the providers of one configuration file as
// it is at the moment of asking, so a change to the file needs no restart.
type File string

// Remote reports whether the named provider sends the conversation off this
// computer, and whether the host has such a provider at all. A file that
// cannot be read has no providers: every name is then unknown, and an
// unknown provider is treated as remote (SPEC 4.1).
func (f File) Remote(name string) (remote, known bool) {
	list, err := All(string(f))
	if err != nil {
		return false, false
	}
	p, ok := Find(list, name)
	return p.Remote, ok
}
