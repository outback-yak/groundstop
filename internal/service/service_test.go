package service

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var spec = Spec{
	Instance: "",
	Exe:      "/Users/me/.local/bin/groundstop",
	Args:     []string{"daemon"},
	StateDir: "/Users/me/.local/state/groundstop",
	LogPath:  "/Users/me/.local/state/groundstop/daemon.log",
}

func TestInstanceNames(t *testing.T) {
	a, b := InstanceFor("/tmp/a"), InstanceFor("/tmp/b")
	if len(a) != 12 || a == b || a != InstanceFor("/tmp/a") {
		t.Fatalf("instances %q and %q", a, b)
	}
	if launchdLabel("") != "io.github.outback-yak.groundstop" || launchdLabel(a) != "io.github.outback-yak.groundstop."+a {
		t.Errorf("launchd labels: %q, %q", launchdLabel(""), launchdLabel(a))
	}
	if systemdUnit("") != "groundstop.service" || systemdUnit(a) != "groundstop-"+a+".service" {
		t.Errorf("systemd units: %q, %q", systemdUnit(""), systemdUnit(a))
	}
}

// What SPEC 3.2 asks of the launch agent: started at login and whenever it
// exits, and stopping it never stops what the daemon started.
func TestLaunchdPlist(t *testing.T) {
	s := spec
	s.Args = []string{"daemon", "--driver", "a<b&c"}
	plist := string(LaunchdPlist(s))
	for _, want := range []string{
		"<key>Label</key>\n\t<string>io.github.outback-yak.groundstop</string>",
		"<string>/Users/me/.local/bin/groundstop</string>\n\t\t<string>daemon</string>\n\t\t<string>--driver</string>\n\t\t<string>a&lt;b&amp;c</string>",
		"<key>GROUNDSTOP_STATE_DIR</key>\n\t\t<string>/Users/me/.local/state/groundstop</string>",
		"<key>RunAtLoad</key>\n\t<true/>",
		"<key>KeepAlive</key>\n\t<true/>",
		"<key>AbandonProcessGroup</key>\n\t<true/>",
		"<key>StandardErrorPath</key>\n\t<string>/Users/me/.local/state/groundstop/daemon.log</string>",
	} {
		if !strings.Contains(plist, want) {
			t.Errorf("the launch agent lacks %q:\n%s", want, plist)
		}
	}
}

func TestSystemdUnit(t *testing.T) {
	s := spec
	s.Instance = "0123456789ab"
	s.Exe = `/home/me/my "bin"/groundstop`
	s.StateDir = "/home/me/100%/$state"
	unit := string(SystemdUnitFile(s))
	for _, want := range []string{
		`ExecStart="/home/me/my \"bin\"/groundstop" "daemon"` + "\n",
		`Environment="GROUNDSTOP_STATE_DIR=/home/me/100%%/$state"` + "\n",
		"Restart=always\n",
		"KillMode=process\n",
		"WantedBy=default.target\n",
	} {
		if !strings.Contains(unit, want) {
			t.Errorf("the unit lacks %q:\n%s", want, unit)
		}
	}
}

// fakeLaunchctl stands in for launchd: it knows which labels are loaded.
type fakeLaunchctl struct {
	loaded map[string]int // target -> pid
	calls  []string
	// lingering is how many more times "print" still finds a service that
	// was booted out, as launchd does while a daemon is stopping.
	lingering int
}

func (f *fakeLaunchctl) run(args ...string) (string, int, error) {
	f.calls = append(f.calls, strings.Join(args, " "))
	switch args[0] {
	case "print":
		if pid, ok := f.loaded[args[1]]; ok {
			return "\tstate = running\n\tpid = " + itoa(pid) + "\n", 0, nil
		}
		if f.lingering > 0 {
			f.lingering--
			return "\tstate = exiting\n", 0, nil
		}
		return "Could not find service", 113, nil
	case "bootstrap":
		label := strings.TrimSuffix(filepath.Base(args[2]), ".plist")
		if _, ok := f.loaded[args[1]+"/"+label]; ok {
			return "Bootstrap failed: 5: Input/output error", 5, nil
		}
		f.loaded[args[1]+"/"+label] = 4242
		return "", 0, nil
	case "bootout":
		delete(f.loaded, args[1])
		return "", 0, nil
	}
	return "", 0, nil
}

func itoa(n int) string {
	var digits []byte
	for ; n > 0; n /= 10 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
	}
	return string(digits)
}

func TestLaunchdInstallAndRemove(t *testing.T) {
	fake := &fakeLaunchctl{loaded: map[string]int{}}
	l := &Launchd{Dir: filepath.Join(t.TempDir(), "LaunchAgents"), Domain: "gui/501", Run: fake.run, Patience: 2 * time.Second}
	target := "gui/501/io.github.outback-yak.groundstop"

	st, err := l.Status("")
	if err != nil || st.Installed || st.Loaded || st.Kind != "launchd" || st.Name != LaunchdLabel {
		t.Fatalf("status before install: %+v, %v", st, err)
	}
	if l.Current(spec) {
		t.Fatal("a service that is not installed counts as current")
	}

	if err := l.Install(spec); err != nil {
		t.Fatal(err)
	}
	st, _ = l.Status("")
	if !st.Installed || !st.Loaded || st.PID != 4242 || !l.Current(spec) {
		t.Fatalf("status after install: %+v", st)
	}
	if fi, err := os.Stat(st.File); err != nil || fi.Mode().Perm() != 0o644 {
		t.Fatalf("the launch agent file: %v, %v", fi, err)
	}

	// Installing again with another definition unloads the old one first,
	// and waits for launchd to let go of it.
	changed := spec
	changed.Args = []string{"daemon", "--driver", "vz"}
	if l.Current(changed) {
		t.Fatal("a changed definition counts as current")
	}
	fake.calls, fake.lingering = nil, 2
	if err := l.Install(changed); err != nil {
		t.Fatal(err)
	}
	calls := strings.Join(fake.calls, "\n")
	bootout, bootstrap := strings.Index(calls, "bootout "+target), strings.Index(calls, "bootstrap gui/501 ")
	if bootout < 0 || bootstrap < bootout || !l.Current(changed) {
		t.Fatalf("reinstall did not unload before loading:\n%s", calls)
	}

	// Another state directory gets a service of its own.
	other := spec
	other.Instance = InstanceFor("/tmp/elsewhere")
	if err := l.Install(other); err != nil {
		t.Fatal(err)
	}
	if !l.Current(changed) || len(fake.loaded) != 2 {
		t.Fatalf("installing a second service disturbed the first: %v", fake.loaded)
	}

	if err := l.Remove(""); err != nil {
		t.Fatal(err)
	}
	st, _ = l.Status("")
	if st.Installed || st.Loaded {
		t.Fatalf("status after remove: %+v", st)
	}
	if st, _ := l.Status(other.Instance); !st.Installed || !st.Loaded {
		t.Fatalf("removing one service removed the other: %+v", st)
	}
	// Removing what is not there succeeds.
	if err := l.Remove(""); err != nil {
		t.Fatal(err)
	}
}

func TestSystemdInstallAndRemove(t *testing.T) {
	var calls []string
	active := false
	s := &Systemd{Dir: filepath.Join(t.TempDir(), "systemd", "user"), Run: func(args ...string) (string, int, error) {
		calls = append(calls, strings.Join(args, " "))
		switch args[0] {
		case "restart":
			active = true
		case "disable":
			active = false
		case "show":
			if active {
				return "ActiveState=active\nMainPID=77\n", 0, nil
			}
			return "ActiveState=inactive\nMainPID=0\n", 0, nil
		}
		return "", 0, nil
	}}
	if err := s.Install(spec); err != nil {
		t.Fatal(err)
	}
	st, err := s.Status("")
	if err != nil || !st.Installed || !st.Loaded || st.PID != 77 || st.Name != "groundstop.service" || !s.Current(spec) {
		t.Fatalf("status after install: %+v, %v", st, err)
	}
	if got := strings.Join(calls[:3], "; "); got != "daemon-reload; enable groundstop.service; restart groundstop.service" {
		t.Fatalf("install ran: %s", got)
	}
	if err := s.Remove(""); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.Status(""); st.Installed || st.Loaded {
		t.Fatalf("status after remove: %+v", st)
	}
}

// The data directory the command line resolved goes to the daemon with the
// state directory: the system starts the service without the user's
// environment. Without one, the definition is as it was.
func TestDataDirIsPassedOn(t *testing.T) {
	s := spec
	if plist := string(LaunchdPlist(s)); strings.Contains(plist, "GROUNDSTOP_DATA_DIR") {
		t.Errorf("a launch agent without a data directory names one:\n%s", plist)
	}
	s.DataDir = "/Volumes/big disk/groundstop & more"
	plist := string(LaunchdPlist(s))
	want := "<key>GROUNDSTOP_STATE_DIR</key>\n\t\t<string>/Users/me/.local/state/groundstop</string>\n" +
		"\t\t<key>GROUNDSTOP_DATA_DIR</key>\n\t\t<string>/Volumes/big disk/groundstop &amp; more</string>\n\t</dict>\n"
	if !strings.Contains(plist, want) {
		t.Errorf("the launch agent lacks %q:\n%s", want, plist)
	}
	unit := string(SystemdUnitFile(s))
	if want := `Environment="GROUNDSTOP_DATA_DIR=/Volumes/big disk/groundstop & more"` + "\n"; !strings.Contains(unit, want) {
		t.Errorf("the unit lacks %q:\n%s", want, unit)
	}
}
