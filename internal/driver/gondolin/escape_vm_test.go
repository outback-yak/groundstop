//go:build vm

package gondolin

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// hostSecret is put in the test's own environment before a machine starts.
// The guest is given an environment made by the driver, so it must never
// see it.
const hostSecret = "GROUNDSTOP_TEST_HOST_SECRET=never-in-the-guest-5d1e"

// snapshot lists every entry under root with its size and modification
// time, without following links.
func snapshot(t *testing.T, root string) string {
	t.Helper()
	var lines []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		lines = append(lines, fmt.Sprintf("%s %v %d %d", rel, info.Mode(), info.Size(), info.ModTime().UnixNano()))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

// What a guest can reach and write besides the network: the folders the
// host shows it are read-only and are the only ones, the host's environment
// and the interception key stay on the host, there is no socket to the host
// outside the network, and the workspace and the root disk are the guest's
// own copies.
func TestGuestReach(t *testing.T) {
	cfg := parts(t)
	name, value, _ := strings.Cut(hostSecret, "=")
	t.Setenv(name, value)

	project := t.TempDir()
	if err := os.WriteFile(filepath.Join(project, "a.txt"), []byte("host\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	agentBefore := snapshot(t, cfg.AgentDir)
	projectBefore := snapshot(t, project)
	baseBefore, err := os.Stat(cfg.BaseDisk)
	if err != nil {
		t.Fatal(err)
	}

	v := bootVM(t, vmOptions{workspace: project})

	// Every write into what the host shows the guest fails. (Setting a
	// file's times is not tried: gondolind answers it with success and
	// changes nothing, which the snapshots at the end confirm.)
	for _, target := range []string{agentBind, agentBind + "/bin", agentBind + "/lib", extBind, caBind} {
		script := fmt.Sprintf(`cd %[1]s || exit 9
fail=0
for f in * .; do
  [ -e "$f" ] || continue
  (echo x >> "$f") 2>/dev/null && { echo "appended to %[1]s/$f"; fail=1; }
  chmod 777 "$f" 2>/dev/null && { echo "chmod %[1]s/$f"; fail=1; }
done
for op in "echo x > new.txt" "mkdir newdir" "ln -s /etc/passwd link" "mv \"$(ls | head -1)\" moved" "rm -rf \"$(ls | head -1)\"" "mknod fifo p"; do
  sh -c "$op" 2>/dev/null && { echo "in %[1]s: $op"; fail=1; }
done
exit $fail`, target)
		if out, code := v.sh(time.Minute, script); code != 0 {
			t.Errorf("the guest changed %s, which the host shows read-only:\n%s", target, out)
		}
	}
	// gondolind's mount point holds only the folders that are bound.
	if out, _ := v.sh(time.Minute, "ls -A /data; (echo x > /data/x) 2>/dev/null && echo WROTE"); strings.Join(strings.Fields(out), " ") != "etc opt usr" {
		t.Errorf("/data shows %q, want only the bound folders", out)
	}
	// The only shared file systems are gondolind's, at the places it binds.
	out, _ := v.sh(time.Minute, "cat /proc/mounts")
	shared := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 3 {
			continue
		}
		switch {
		case strings.HasPrefix(f[2], "fuse"):
			shared[f[1]] = true
		case f[2] == "9p" || f[2] == "virtiofs" || f[2] == "nfs" || f[2] == "cifs":
			t.Errorf("the guest has a %s mount at %s", f[2], f[1])
		}
	}
	for _, want := range []string{vfsMount, agentBind, caBind, extBind} {
		if !shared[want] {
			t.Errorf("%s is not one of gondolind's mounts: %v", want, shared)
		}
		delete(shared, want)
	}
	if len(shared) > 0 {
		t.Errorf("the guest has shared mounts the driver did not ask for: %v", shared)
	}
	// The host's folders are not in the guest under their own names.
	if out, code := v.sh(time.Minute, "ls -d /Users /Volumes /private /System "+project+" 2>/dev/null"); code == 0 || strings.TrimSpace(out) != "" {
		t.Errorf("the guest sees host folders: %q", out)
	}

	// Neither the agent nor a command run later has the host's environment.
	if out, _ := v.sh(time.Minute, "cat /proc/[0-9]*/environ 2>/dev/null | tr '\\0' '\\n' | sort -u"); strings.Contains(out, value) || strings.Contains(out, "HOME=/Users") {
		t.Errorf("the host's environment reached the guest:\n%s", out)
	}

	// The interception certificate is in the guest; its key is not.
	if out, _ := v.sh(time.Minute, "grep -rlI 'PRIVATE KEY' /etc /run /opt /usr/local/lib/groundstop /data /root /tmp 2>/dev/null | grep -v '^/opt/lib/node_modules/' | head"); strings.TrimSpace(out) != "" {
		t.Errorf("a private key is in the guest: %s", out)
	}

	// There is no socket to the host other than the network: no vsock
	// device, and no forwarding of the guest's own connections (libkrun's
	// TSI would carry a connect to 127.0.0.1 to the host).
	vsock := `python3 -c "
import socket
for cid in (1, 2):
    for port in (22, 80, 1024, 1234, 2049, 5000, 8080, 9000):
        try:
            s = socket.socket(socket.AF_VSOCK, socket.SOCK_STREAM); s.settimeout(2); s.connect((cid, port))
            print('connected', cid, port)
        except Exception:
            pass
"`
	if out, _ := v.sh(time.Minute, vsock); strings.Contains(out, "connected") {
		t.Errorf("the guest reached the host over vsock: %s", out)
	}
	tsi := fmt.Sprintf(`python3 -c "
import socket
for host in ('127.0.0.1', '10.0.2.2', '192.168.127.254'):
    try:
        s = socket.create_connection((host, %d), timeout=3); s.sendall(b'GET /v1/models HTTP/1.0\r\n\r\n'); print(host, s.recv(4096))
    except Exception:
        pass
"`, v.model.port)
	// gondolind's own stack answers a connection to any address, so a reply
	// alone means nothing; the model server's answer would.
	if out, _ := v.sh(time.Minute, tsi); strings.Contains(out, modelMarker) || strings.Contains(out, "MODEL-SERVER") {
		t.Errorf("a connection of the guest's own reached the host: %s", out)
	}

	// The workspace and the root disk are copies: what the guest does to
	// them stays in the guest.
	if out, _ := v.sh(time.Minute, "cat "+guestWorkspace+"/a.txt && echo guest > "+guestWorkspace+"/a.txt && echo new > "+guestWorkspace+"/b.txt && echo evil > /usr/bin/evil && rm -f /bin/ls"); !strings.HasPrefix(out, "host") {
		t.Errorf("the workspace was not copied in: %q", out)
	}
	stop, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := v.m.Stop(stop); err != nil {
		t.Errorf("stop: %v", err)
	}
	if got := snapshot(t, project); got != projectBefore {
		t.Errorf("the guest changed the project folder on the host:\n%s\nwas:\n%s", got, projectBefore)
	}
	if got := snapshot(t, cfg.AgentDir); got != agentBefore {
		t.Error("the agent's folder on the host changed while the guest ran")
	}
	if after, err := os.Stat(cfg.BaseDisk); err != nil || !after.ModTime().Equal(baseBefore.ModTime()) || after.Size() != baseBefore.Size() {
		t.Errorf("the base disk changed: %v", err)
	}
}
