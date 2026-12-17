package daemon

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/flock"
	"github.com/outback-yak/groundstop/internal/proc"
	"github.com/outback-yak/groundstop/internal/statedir"
	"github.com/outback-yak/groundstop/internal/webapp"
)

// Signing a browser in to the web app (SPEC 13.1).
//
// The daemon makes the sign-in codes and is the only one who can say whether
// a code is good. The web app, which a browser can reach over loopback,
// holds no code: it asks the daemon, over the socket, about the one a
// browser shows it.

const (
	// codeLifetime is how long a sign-in code works.
	codeLifetime = 60 * time.Second
	// codeBytes is the size of a code before it is written as text.
	codeBytes = 32
	// maxCodes bounds the codes waiting to be spent. Nothing needs more
	// than a few; the bound keeps a loop of sign-ins from growing the map.
	maxCodes = 64
)

// signinCodes holds the codes that were given out and not yet spent. Only a
// hash of each is kept.
type signinCodes struct {
	mu    sync.Mutex
	now   func() time.Time
	codes map[[sha256.Size]byte]signinCode
}

type signinCode struct {
	expires time.Time
	sandbox string
}

func newSigninCodes(now func() time.Time) *signinCodes {
	return &signinCodes{now: now, codes: map[[sha256.Size]byte]signinCode{}}
}

// issue makes a fresh code: 32 bytes from the operating system's
// cryptographic generator, good once, for codeLifetime.
func (c *signinCodes) issue(sandbox string) (string, error) {
	var raw [codeBytes]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	code := base64.RawURLEncoding.EncodeToString(raw[:])
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	for key, entry := range c.codes {
		if !now.Before(entry.expires) {
			delete(c.codes, key)
		}
	}
	for len(c.codes) >= maxCodes {
		// Drop the code closest to its end.
		var oldest [sha256.Size]byte
		var at time.Time
		for key, entry := range c.codes {
			if at.IsZero() || entry.expires.Before(at) {
				oldest, at = key, entry.expires
			}
		}
		delete(c.codes, oldest)
	}
	c.codes[sha256.Sum256([]byte(code))] = signinCode{expires: now.Add(codeLifetime), sandbox: sandbox}
	return code, nil
}

// redeem spends a code. A code that is unknown, expired or already used is
// refused, and no answer says which of the three it was.
func (c *signinCodes) redeem(code string) (sandbox string, ok bool) {
	key := sha256.Sum256([]byte(code))
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, found := c.codes[key]
	if !found {
		return "", false
	}
	delete(c.codes, key)
	if !c.now().Before(entry.expires) {
		return "", false
	}
	return entry.sandbox, true
}

func (d *Daemon) routeWeb(w http.ResponseWriter, r *http.Request, rest []string) {
	if len(rest) != 1 {
		writeError(w, http.StatusNotFound, api.CodeNotFound, "no such route")
		return
	}
	switch rest[0] {
	case "signin":
		if method(w, r, http.MethodPost) {
			d.handleSignin(w, r)
		}
	case "redeem":
		if method(w, r, http.MethodPost) {
			d.handleRedeem(w, r)
		}
	default:
		writeError(w, http.StatusNotFound, api.CodeNotFound, "no such route")
	}
}

// handleSignin answers POST /v1/web/signin: it starts the web app if
// none is running and returns a sign-in address with a fresh code. Holding
// the socket is the authentication, as for every route.
func (d *Daemon) handleSignin(w http.ResponseWriter, r *http.Request) {
	var req api.SigninRequest
	if !decodeBody(w, r, &req, true) {
		return
	}
	if req.Sandbox != "" {
		if _, err := d.inspect(req.Sandbox, false); err != nil {
			writeError(w, http.StatusNotFound, api.CodeNotFound, "no such sandbox")
			return
		}
	}
	info, err := d.ensureWeb()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, api.CodeWebUnavailable, err.Error())
		return
	}
	code, err := d.codes.issue(req.Sandbox)
	if err != nil {
		writeError(w, http.StatusInternalServerError, api.CodeInternal, err.Error())
		return
	}
	base := webapp.Address(info.Port)
	writeJSON(w, http.StatusOK, api.Signin{
		URL:       base + "signin?code=" + code,
		ExpiresIn: int(codeLifetime / time.Second),
		Web:       base,
		Sandbox:   req.Sandbox,
	})
}

// handleRedeem answers POST /v1/web/redeem, the helper's question about a
// code a browser showed it.
func (d *Daemon) handleRedeem(w http.ResponseWriter, r *http.Request) {
	var req api.RedeemRequest
	if !decodeBody(w, r, &req, false) {
		return
	}
	sandbox, ok := d.codes.redeem(req.Code)
	if !ok {
		writeError(w, http.StatusForbidden, api.CodeSigninRefused, "this sign-in code is unknown, expired or already used")
		return
	}
	writeJSON(w, http.StatusOK, api.Redeemed{Sandbox: sandbox})
}

// decodeBody reads a JSON request body. With optional set, no body at all
// is accepted.
func decodeBody(w http.ResponseWriter, r *http.Request, into any, optional bool) bool {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	err := dec.Decode(into)
	if err == nil || (optional && errors.Is(err, io.EOF)) {
		return true
	}
	writeError(w, http.StatusBadRequest, api.CodeBadRequest, "the request body is not valid: "+err.Error())
	return false
}

// ensureWeb returns the running web app, starting one if there is
// none. Whether a helper is alive is decided by its lock, as for a
// supervisor.
func (d *Daemon) ensureWeb() (webapp.Info, error) {
	d.webMu.Lock()
	defer d.webMu.Unlock()

	lock, err := flock.TryLock(d.layout.WebLock())
	if errors.Is(err, flock.ErrLocked) {
		// A helper holds the lock. It writes its port once it listens.
		return waitWeb(d.layout, 0, nil)
	}
	if err != nil {
		return webapp.Info{}, err
	}
	defer lock.Close() // the helper holds its own reference by then

	// The lock is ours, so what the file says is about a helper that is gone.
	_ = os.Remove(d.layout.WebFile())
	logf, err := os.OpenFile(d.layout.WebLog(), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return webapp.Info{}, err
	}
	defer logf.Close()

	args := append(append([]string{}, d.opt.ExeArgs...), webapp.Command, webapp.ServeCommand, "--lock-fd", fmt.Sprint(webapp.LockFD))
	cmd := exec.Command(d.opt.Exe, args...)
	cmd.Dir = d.layout.Root
	cmd.Env = append(os.Environ(), statedir.EnvVar+"="+d.layout.Root)
	cmd.Stdin = nil
	cmd.Stdout = logf
	cmd.Stderr = logf
	cmd.ExtraFiles = []*os.File{lock} // becomes file descriptor 3 in the child
	// A session of its own: the helper outlives the daemon, so a daemon the
	// service restarts does not end the user's web app session.
	proc.Detach(cmd)
	if err := cmd.Start(); err != nil {
		return webapp.Info{}, fmt.Errorf("start the web app: %w", err)
	}
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()

	info, err := waitWeb(d.layout, cmd.Process.Pid, exited)
	if err != nil {
		return webapp.Info{}, err
	}
	d.log.Info("web app started", "pid", info.PID, "port", info.Port)
	return info, nil
}

// waitWeb waits for the helper to say where it listens. pid, when not 0,
// is the helper just started; exited closes if that helper ends first.
func waitWeb(layout statedir.Layout, pid int, exited <-chan struct{}) (webapp.Info, error) {
	deadline := time.Now().Add(5 * time.Second)
	for {
		info, err := webapp.ReadInfo(layout)
		if err == nil && (pid == 0 || info.PID == pid) {
			return info, nil
		}
		select {
		case <-exited:
			return webapp.Info{}, fmt.Errorf("the web app could not start: %s", lastLine(layout.WebLog()))
		default:
		}
		if time.Now().After(deadline) {
			return webapp.Info{}, fmt.Errorf("the web app did not say where it listens; see %s", layout.WebLog())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// lastLine is the last line of a small log file, for an error message.
func lastLine(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return "no log at " + path
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if last := strings.TrimSpace(lines[len(lines)-1]); last != "" {
		return last
	}
	return "see " + path
}
