package gondolin

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/outback-yak/groundstop/internal/piconfig"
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
// list of models, which holds the sandbox's one model, and its settings
// (package piconfig). The guest calls the model by the gateway's name; the
// model server itself is asked how it was started.
func (m *machine) guestModels(ctx context.Context) (models, settings string, err error) {
	server := fmt.Sprintf("http://%s:%d", m.cfg.Model.Host, m.cfg.Model.Port)
	return piconfig.Files(ctx, m.cfg.Model.ID, server, "http://"+modelHost+"/v1", m.drv.cfg.PiModels)
}
