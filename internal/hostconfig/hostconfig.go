// Package hostconfig reads config.toml, the host's own configuration
// (SPEC section 3.1). The file is written by the user, never by a project,
// so nothing in it needs acceptance.
//
// This package reads the [web], [naming], [models], [host_agents] and [gondolin] tables, and says
// where the data directory is, in which the driver's parts are found when [gondolin]
// does not name them. The [providers] table
// is package provider's. Tables it does not know belong to parts that are
// not built yet (limits, protected paths) and are left alone; a key it does
// not know inside its own tables is an error, so that a misspelled setting
// is noticed instead of ignored.
package hostconfig

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"

	"github.com/BurntSushi/toml"
)

// Defaults of the web app (SPEC 13.1).
const (
	DefaultWebPort         = 4781
	DefaultIdleTimeout     = 30 * time.Minute
	DefaultSessionLifetime = 12 * time.Hour
)

// Config is the host configuration.
type Config struct {
	Web        Web
	Naming     Naming
	Models     Models
	HostAgents HostAgents
	Gondolin   Gondolin
}

// HostAgents is the [host_agents] table (SPEC 14.1).
type HostAgents struct {
	// Allowed lets a sandbox run its agent on this computer itself, with
	// the user's rights, when the user confirms it as it starts. It is off
	// unless the user turns it on.
	Allowed bool
}

// Models is the [models] table.
type Models struct {
	// Default names the provider a sandbox uses when its sandbox file
	// names none and Groundstop runs none, or several, of the local ones
	// (SPEC 8.1). Empty means no default.
	Default string
}

// modelName is the shape of a provider name (package provider's rule,
// kept here so that this package imports none of Groundstop's).
var modelName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

// How the daemon names a sandbox that has no name of its own (SPEC 8.1).
const (
	// NamingModel asks the sandbox's own model for a short title.
	NamingModel = "model"
	// NamingTask names it after the first words of its task, or of the
	// user's first message, with no model call.
	NamingTask = "task"
	// NamingFolder names it after its project folder.
	NamingFolder = "folder"
)

// ValidNamingMode reports whether s is a mode of the [naming] table.
func ValidNamingMode(s string) bool {
	return s == NamingModel || s == NamingTask || s == NamingFolder
}

// Naming is the [naming] table.
type Naming struct {
	// Mode is NamingModel, NamingTask or NamingFolder.
	Mode string
}

// Gondolin says where the parts of the Gondolin virtual machine driver are
// (SPEC 14). All of them are files on this computer, by absolute path. A
// part that config.toml does not name is looked for in the data directory
// (Runtime), which is where "make runtime" and "groundstop image" put them.
type Gondolin struct {
	// Gondolind is Gondolin's native host engine.
	Gondolind string
	// KrunRunner is the program that runs one libkrun machine.
	KrunRunner string
	// Kernel and Initrd boot the guest.
	Kernel string
	Initrd string
	// BaseDisk is the root disk every sandbox starts from, as a copy.
	BaseDisk string
	// AgentDir holds the agent and is shown to the guest, read-only, at /opt.
	AgentDir string
	// PiModels, when set, is a list of models in pi's own format that is
	// asked before Groundstop's catalog (package modelcatalog).
	PiModels string
}

// DataDir is where Groundstop keeps what it needs to run a machine: the
// engine, the guest's kernel, the agent and the images. It is the first of
// $GROUNDSTOP_DATA_DIR, $XDG_DATA_HOME/groundstop and
// ~/.local/share/groundstop. Unlike the state directory it holds nothing of
// a sandbox, so several state directories can share it.
func DataDir() string {
	if dir := os.Getenv("GROUNDSTOP_DATA_DIR"); filepath.IsAbs(dir) {
		return filepath.Clean(dir)
	}
	if dir := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(dir) {
		return filepath.Join(dir, "groundstop")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".local", "share", "groundstop")
}

// Runtime is the layout of a data directory.
type Runtime struct{ Root string }

// DefaultRuntime is the runtime in DataDir.
func DefaultRuntime() Runtime { return Runtime{Root: DataDir()} }

// Engine holds Gondolin's programs: gondolind, the gondolin command and the
// libkrun runner.
func (r Runtime) Engine() string { return filepath.Join(r.Root, "engine") }

// GondolinCLI is Gondolin's own command, which fetches the guest's parts.
func (r Runtime) GondolinCLI() string { return filepath.Join(r.Root, "engine", "gondolin") }

// Guest holds what boots a guest: the kernel, the initrd, and the stock root
// file system an image is built from.
func (r Runtime) Guest() string { return filepath.Join(r.Root, "guest") }

// StockRootFS is the root file system "groundstop image build" starts from.
func (r Runtime) StockRootFS() string { return filepath.Join(r.Root, "guest", "rootfs.ext4") }

// Images holds the base disks.
func (r Runtime) Images() string { return filepath.Join(r.Root, "images") }

// Gondolin is where each part of the driver is in this runtime.
func (r Runtime) Gondolin() Gondolin {
	return Gondolin{
		Gondolind:  filepath.Join(r.Root, "engine", "gondolind"),
		KrunRunner: filepath.Join(r.Root, "engine", "krun-runner", "bin", "gondolin-krun-runner"),
		Kernel:     filepath.Join(r.Root, "guest", "kernel"),
		Initrd:     filepath.Join(r.Root, "guest", "initrd"),
		BaseDisk:   filepath.Join(r.Root, "images", "base.img"),
		AgentDir:   filepath.Join(r.Root, "agent"),
	}
}

// withDefaults fills the parts config.toml left out from the runtime.
func (g Gondolin) withDefaults(r Runtime) Gondolin {
	if r.Root == "" {
		return g
	}
	d := r.Gondolin()
	for _, f := range []struct{ set, def *string }{
		{&g.Gondolind, &d.Gondolind}, {&g.KrunRunner, &d.KrunRunner}, {&g.Kernel, &d.Kernel},
		{&g.Initrd, &d.Initrd}, {&g.BaseDisk, &d.BaseDisk}, {&g.AgentDir, &d.AgentDir},
	} {
		if *f.set == "" {
			*f.set = *f.def
		}
	}
	return g
}

// Missing lists the settings a sandbox cannot start without.
func (g Gondolin) Missing() []string {
	var missing []string
	for name, value := range map[string]string{
		"gondolind": g.Gondolind, "krun_runner": g.KrunRunner, "kernel": g.Kernel,
		"initrd": g.Initrd, "base_disk": g.BaseDisk, "agent_dir": g.AgentDir,
	} {
		if value == "" {
			missing = append(missing, name)
		}
	}
	sort.Strings(missing)
	return missing
}

// Web configures the web app.
type Web struct {
	// Port is the loopback port the helper listens on. 0 lets the system
	// pick a free one each time the helper starts.
	Port int
	// IdleTimeout is how long the helper stays with no page connected.
	IdleTimeout time.Duration
	// SessionLifetime is the longest a web app session lasts.
	SessionLifetime time.Duration
}

// Defaults returns the configuration of a host with no config.toml.
func Defaults() Config {
	return Config{Web: Web{
		Port:            DefaultWebPort,
		IdleTimeout:     DefaultIdleTimeout,
		SessionLifetime: DefaultSessionLifetime,
	}, Naming: Naming{Mode: NamingModel}}
}

// maxBytes is the largest config.toml this build reads.
const maxBytes = 1 << 20

// Load reads the configuration at path. A missing file means the defaults.
// The parts of the Gondolin driver that the file does not name are those of
// the data directory.
func Load(path string) (Config, error) {
	cfg, err := load(path)
	cfg.Gondolin = cfg.Gondolin.withDefaults(DefaultRuntime())
	return cfg, err
}

func load(path string) (Config, error) {
	cfg := Defaults()
	fi, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > maxBytes {
		return cfg, fmt.Errorf("%s must be a regular file of at most %d bytes", path, maxBytes)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return cfg, err
	}
	var raw map[string]any
	if _, err := toml.Decode(string(data), &raw); err != nil {
		return cfg, fmt.Errorf("%s: %w", path, err)
	}
	if v, ok := raw["gondolin"]; ok {
		table, ok := v.(map[string]any)
		if !ok {
			return Defaults(), fmt.Errorf("%s: gondolin must be a table", path)
		}
		fields := map[string]*string{
			"gondolind": &cfg.Gondolin.Gondolind, "krun_runner": &cfg.Gondolin.KrunRunner,
			"kernel": &cfg.Gondolin.Kernel, "initrd": &cfg.Gondolin.Initrd,
			"base_disk": &cfg.Gondolin.BaseDisk, "agent_dir": &cfg.Gondolin.AgentDir,
			"pi_models": &cfg.Gondolin.PiModels,
		}
		for key, value := range table {
			field, known := fields[key]
			s, isText := value.(string)
			switch {
			case !known:
				return Defaults(), fmt.Errorf("%s: gondolin.%s is not a setting this version knows", path, key)
			case !isText || !filepath.IsAbs(s):
				return Defaults(), fmt.Errorf("%s: gondolin.%s must be an absolute path", path, key)
			}
			*field = s
		}
	}
	if v, ok := raw["naming"]; ok {
		table, ok := v.(map[string]any)
		if !ok {
			return Defaults(), fmt.Errorf("%s: naming must be a table", path)
		}
		for key, value := range table {
			s, _ := value.(string)
			switch {
			case key != "mode":
				return Defaults(), fmt.Errorf("%s: naming.%s is not a setting this version knows (mode)", path, key)
			case !ValidNamingMode(s):
				return Defaults(), fmt.Errorf(`%s: naming.mode must be "model", "task" or "folder"`, path)
			}
			cfg.Naming.Mode = s
		}
	}
	if v, ok := raw["host_agents"]; ok {
		table, ok := v.(map[string]any)
		if !ok {
			return Defaults(), fmt.Errorf("%s: host_agents must be a table", path)
		}
		for key, value := range table {
			b, isBool := value.(bool)
			switch {
			case key != "allowed":
				return Defaults(), fmt.Errorf("%s: host_agents.%s is not a setting this version knows (allowed)", path, key)
			case !isBool:
				return Defaults(), fmt.Errorf("%s: host_agents.allowed must be true or false", path)
			}
			cfg.HostAgents.Allowed = b
		}
	}
	if v, ok := raw["models"]; ok {
		table, ok := v.(map[string]any)
		if !ok {
			return Defaults(), fmt.Errorf("%s: models must be a table", path)
		}
		for key, value := range table {
			s, _ := value.(string)
			switch {
			case key != "default":
				return Defaults(), fmt.Errorf("%s: models.%s is not a setting this version knows (default)", path, key)
			case !modelName.MatchString(s):
				return Defaults(), fmt.Errorf(`%s: models.default must name a model provider, such as "qwen4s"`, path)
			}
			cfg.Models.Default = s
		}
	}
	v, ok := raw["web"]
	if !ok {
		return cfg, nil
	}
	table, ok := v.(map[string]any)
	if !ok {
		return cfg, fmt.Errorf("%s: web must be a table", path)
	}
	for key, value := range table {
		var err error
		switch key {
		case "port":
			n, ok := value.(int64)
			if !ok || n < 0 || n > 65535 {
				err = errors.New("must be a port number, or 0 for any free port")
			}
			cfg.Web.Port = int(n)
		case "idle_timeout":
			cfg.Web.IdleTimeout, err = duration(value, time.Second, 24*time.Hour)
		case "session_lifetime":
			cfg.Web.SessionLifetime, err = duration(value, time.Minute, 7*24*time.Hour)
		default:
			err = errors.New("is not a setting this version knows (port, idle_timeout, session_lifetime)")
		}
		if err != nil {
			return Defaults(), fmt.Errorf("%s: web.%s %w", path, key, err)
		}
	}
	return cfg, nil
}

// duration reads a time span written as text, such as "30m" or "12h".
func duration(v any, min, max time.Duration) (time.Duration, error) {
	s, ok := v.(string)
	if !ok {
		return 0, errors.New(`must be a time span in quotes, such as "30m"`)
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, errors.New(`must be a time span such as "30m" or "12h"`)
	}
	if d < min || d > max {
		return 0, fmt.Errorf("must be between %s and %s", min, max)
	}
	return d, nil
}
