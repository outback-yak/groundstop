// Package webapp is the web app: the process that serves the web app
// on loopback and signs browsers in (SPEC section 13.1).
//
// The daemon does not listen on TCP. A page in a browser can only be reached
// over TCP, so this helper stands between the two: it listens on 127.0.0.1
// and passes what a signed-in page asks on to the daemon over the socket. It
// has no rights of its own beyond that socket.
//
// Any program on the computer, and any page in the browser, can try the
// helper's address. What they meet:
//
//   - every request must name the helper's own address in Host, so a renamed
//     address (DNS rebinding) reaches nothing;
//   - every request except the sign-in must carry a session cookie, which is
//     HttpOnly and SameSite=Strict;
//   - a request that changes anything must carry a matching Origin;
//   - sessions live in this process's memory and end with it.
package webapp

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/client"
	"github.com/outback-yak/groundstop/internal/flock"
	"github.com/outback-yak/groundstop/internal/hostconfig"
	"github.com/outback-yak/groundstop/internal/logfile"
	"github.com/outback-yak/groundstop/internal/statedir"
	"github.com/outback-yak/groundstop/internal/store"
	"github.com/outback-yak/groundstop/internal/version"
)

// Command is the subcommand of the groundstop binary that runs the helper.
// The daemon re-executes the binary with it when a sign-in is asked for.
const Command = "web"

// ServeCommand follows Command: "groundstop web serve" is this process.
const ServeCommand = "serve"

// LockFD is the file descriptor on which the daemon passes the helper its
// lock: the first one after standard error.
const LockFD = 3

// Info is what a running helper writes to web.json.
type Info struct {
	PID     int    `json:"pid"`
	Port    int    `json:"port"`
	Started string `json:"started"`
}

// ReadInfo reads what the helper of a state directory wrote about itself.
// It says nothing about whether that helper is still alive: the lock does.
func ReadInfo(layout statedir.Layout) (Info, error) {
	var info Info
	b, err := os.ReadFile(layout.WebFile())
	if err != nil {
		return info, err
	}
	if err := json.Unmarshal(b, &info); err != nil {
		return info, err
	}
	if info.PID <= 1 || info.Port <= 0 || info.Port > 65535 {
		return info, errors.New("web.json is incomplete")
	}
	return info, nil
}

// Address is where the web app is reached on a port. It names the loopback
// address by number: a cookie belongs to one host name, and the helper
// listens on this one.
func Address(port int) string {
	return "http://127.0.0.1:" + strconv.Itoa(port) + "/"
}

// Running reports whether a helper holds the lock of a state directory.
func Running(layout statedir.Layout) bool {
	return flock.Held(layout.WebLock())
}

// Stop ends the web app of a state directory, and with it every
// session. It reports false when no helper was running.
func Stop(layout statedir.Layout) (bool, error) {
	if !Running(layout) {
		return false, nil
	}
	// The lock is held, so the file was written by the helper that holds it:
	// a helper replaces the file when it starts.
	var info Info
	var err error
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if info, err = ReadInfo(layout); err == nil || time.Now().After(deadline) {
			break
		}
		if !Running(layout) {
			return true, nil
		}
	}
	if err != nil {
		return false, fmt.Errorf("a web app is running but %s does not name it: %w", layout.WebFile(), err)
	}
	_ = syscall.Kill(info.PID, syscall.SIGTERM)
	deadline := time.Now().Add(5 * time.Second)
	for Running(layout) {
		if time.Now().After(deadline) {
			_ = syscall.Kill(info.PID, syscall.SIGKILL)
			deadline = time.Now().Add(2 * time.Second)
			for Running(layout) {
				if time.Now().After(deadline) {
					return false, fmt.Errorf("the web app (process %d) did not stop", info.PID)
				}
				time.Sleep(20 * time.Millisecond)
			}
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	// Letting go of the lock is the helper's last act, not its end: wait a
	// moment for the process itself to be gone too, and reaped by whoever
	// started it, so that a web app that was stopped is no longer listed
	// among this user's processes.
	for deadline := time.Now().Add(2 * time.Second); syscall.Kill(info.PID, 0) == nil && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
	_ = os.Remove(layout.WebFile())
	return true, nil
}

// Options configure a helper.
type Options struct {
	Layout statedir.Layout
	Config hostconfig.Web
	// Lock is the helper's lock, already held. Nil means take it.
	Lock *os.File
	Log  *slog.Logger
}

// ErrAlreadyRunning means another helper serves this state directory.
var ErrAlreadyRunning = errors.New("a web app is already running on this state directory")

//go:embed web
var web embed.FS

// Run serves the web app until ctx is done or no page has been connected for
// the idle timeout.
func Run(ctx context.Context, opt Options) error {
	lock := opt.Lock
	if lock == nil {
		var err error
		lock, err = flock.TryLock(opt.Layout.WebLock())
		if errors.Is(err, flock.ErrLocked) {
			return ErrAlreadyRunning
		}
		if err != nil {
			return err
		}
	}
	defer lock.Close()
	stopLog := logfile.Keep(opt.Layout.WebLog(), logfile.SupervisorMax, time.Minute)
	defer stopLog()
	log := opt.Log
	if log == nil {
		log = slog.New(slog.NewTextHandler(os.Stderr, nil))
	}

	// Loopback only, and by number: nothing off this computer can connect.
	ln, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(opt.Config.Port)))
	if err != nil {
		return fmt.Errorf("%w (another program has the port; set [web] port in %s)", err, opt.Layout.ConfigFile())
	}
	port := ln.Addr().(*net.TCPAddr).Port
	s := newServer(opt, port, time.Now)

	if err := store.WriteJSON(opt.Layout.WebFile(), Info{PID: os.Getpid(), Port: port, Started: store.Now()}); err != nil {
		ln.Close()
		return err
	}
	defer os.Remove(opt.Layout.WebFile())

	srv := &http.Server{
		Handler:           s,
		ReadHeaderTimeout: 10 * time.Second,
		// No write timeout: event streams stay open.
		ErrorLog: slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
	log.Info("web app started", "address", Address(port), "idle_timeout", opt.Config.IdleTimeout.String())

	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	tick := time.NewTicker(min(opt.Config.IdleTimeout/4+time.Millisecond, 30*time.Second))
	defer tick.Stop()
	reason := "asked to stop"
wait:
	for {
		select {
		case err := <-served:
			return err
		case <-ctx.Done():
			break wait
		case <-tick.C:
			if s.idleFor() >= opt.Config.IdleTimeout {
				reason = "no page connected for " + opt.Config.IdleTimeout.String()
				break wait
			}
		}
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		srv.Close() // open event streams do not end by themselves
	}
	log.Info("web app stopped; every web app session ended", "reason", reason)
	return nil
}

// server answers the browser.
type server struct {
	opt    Options
	port   int
	now    func() time.Time
	daemon *client.Client
	proxy  *httputil.ReverseProxy
	cookie string // the name of the session cookie

	mu       sync.Mutex
	sessions map[[sha256.Size]byte]time.Time // hash of the cookie -> when it was made

	lastActive atomic.Int64 // unix nanoseconds of the last signed-in request
	streams    atomic.Int64 // event streams open right now
}

// maxSessions bounds the sessions kept. One browser needs one.
const maxSessions = 32

// maxBody is the largest request body passed on to the daemon.
const maxBody = 2 << 20

// maxMessageBody is the same for a message to an agent, which may carry
// images.
const maxMessageBody = 56 << 20

func newServer(opt Options, port int, now func() time.Time) *server {
	s := &server{
		opt: opt, port: port, now: now,
		daemon:   client.New(opt.Layout.Socket()),
		sessions: map[[sha256.Size]byte]time.Time{},
		// A cookie is not kept apart by port, so the name carries it: the
		// web app of another state directory does not replace this session.
		cookie: "groundstop_" + strconv.Itoa(port),
	}
	s.lastActive.Store(now().UnixNano())
	s.proxy = &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme, pr.Out.URL.Host, pr.Out.Host = "http", client.Host, client.Host
			pr.Out.URL.Path = strings.TrimPrefix(pr.In.URL.Path, "/api")
			pr.Out.URL.RawPath = ""
			// The session is the helper's business, not the daemon's.
			pr.Out.Header.Del("Cookie")
			pr.Out.Header.Del("Origin")
			pr.Out.Header.Del("Referer")
			// The daemon is told which requests come from a page: some it
			// takes from the command line only. A page cannot leave this
			// out or say otherwise.
			pr.Out.Header.Set(api.HeaderVia, "web")
		},
		Transport:     client.Transport(opt.Layout.Socket()),
		FlushInterval: -1, // event streams are passed on as they arrive
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			writeError(w, http.StatusBadGateway, "daemon_not_running", "the Groundstop daemon does not answer; start it with: groundstop start")
		},
	}
	return s
}

// idleFor is how long no page has been connected.
func (s *server) idleFor() time.Duration {
	if s.streams.Load() > 0 {
		return 0
	}
	return s.now().Sub(time.Unix(0, s.lastActive.Load()))
}

// contentPolicy is sent with every page: scripts, styles and requests only
// from the helper itself, and no framing.
const contentPolicy = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data: blob:; " +
	"font-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", contentPolicy)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Cache-Control", "no-store")

	// The address in Host must be the helper's own. A page that reached
	// this port through a name it controls gets nothing.
	port := strconv.Itoa(s.port)
	if r.Host != "127.0.0.1:"+port && r.Host != "localhost:"+port {
		writeError(w, http.StatusForbidden, "forbidden", "unexpected Host")
		return
	}
	origin := "http://" + r.Host
	if o := r.Header.Get("Origin"); o != "" && o != origin {
		writeError(w, http.StatusForbidden, "forbidden", "cross-origin request refused")
		return
	}
	path := r.URL.Path

	// The sign-in is the one request that needs no session: the code is
	// its proof.
	if path == "/signin" {
		if r.Method != http.MethodGet {
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "sign in with GET")
			return
		}
		s.signin(w, r)
		return
	}

	key, ok := s.session(r)
	if !ok {
		if strings.HasPrefix(path, "/api/") || r.Method != http.MethodGet {
			writeError(w, http.StatusUnauthorized, "signed_out", "not signed in; run: groundstop web start")
			return
		}
		s.notice(w, http.StatusUnauthorized, "Signed out", "This browser is not signed in to the web app.")
		return
	}
	read := r.Method == http.MethodGet || r.Method == http.MethodHead
	if !read {
		// A request that changes anything says where it comes from. A
		// browser sends Origin with every such request a page makes.
		if r.Header.Get("Origin") != origin {
			writeError(w, http.StatusForbidden, "forbidden", "a request that changes anything must carry the web app's own Origin")
			return
		}
	}
	// Browsers say how a request relates to the page that made it. One made
	// by a page of another origin is refused even with the cookie, which
	// loopback pages on other ports would otherwise share.
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		writeError(w, http.StatusForbidden, "forbidden", "cross-origin request refused")
		return
	}
	s.lastActive.Store(s.now().UnixNano())

	switch {
	case path == "/signout":
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "sign out with POST")
			return
		}
		s.mu.Lock()
		delete(s.sessions, key)
		s.mu.Unlock()
		http.SetCookie(w, &http.Cookie{Name: s.cookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode})
		w.WriteHeader(http.StatusNoContent)
	case path == "/api/session":
		if !read {
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "read only")
			return
		}
		s.mu.Lock()
		made := s.sessions[key]
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{
			"expires":     store.FormatTime(made.Add(s.opt.Config.SessionLifetime)),
			"helper":      version.Version,
			"state_dir":   s.opt.Layout.Root,
			"idle_exit_s": int(s.opt.Config.IdleTimeout / time.Second),
		})
	case path == "/api/version" || strings.HasPrefix(path, "/api/"+version.API+"/"):
		s.forward(w, r)
	case strings.HasPrefix(path, "/api/"):
		writeError(w, http.StatusNotFound, api.CodeNotFound, "no such route")
	case !read:
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "this address is read only")
	case path == "/" || path == "/overview" || path == "/new" || path == "/settings" || path == "/welcome" || isSandboxPage(path):
		s.file(w, "index.html", "text/html; charset=utf-8")
	case path == "/favicon.ico":
		s.file(w, "mark.svg", "image/svg+xml")
	case strings.HasPrefix(path, "/assets/"):
		// Any file of the page, by its extension. The names are checked
		// against what is built into the binary, so nothing else is read.
		name := strings.TrimPrefix(path, "/assets/")
		contentType, known := assetTypes[filepath.Ext(name)]
		if !known || name == "index.html" || !fs.ValidPath(name) {
			s.notice(w, http.StatusNotFound, "Not found", "The web app has no file at this address.")
			return
		}
		s.file(w, name, contentType)
	default:
		s.notice(w, http.StatusNotFound, "Not found", "The web app has no page at this address.")
	}
}

// assetTypes are the kinds of file the page is made of.
var assetTypes = map[string]string{
	".js": "text/javascript; charset=utf-8", ".css": "text/css; charset=utf-8", ".svg": "image/svg+xml",
	".woff2": "font/woff2", ".woff": "font/woff", ".ttf": "font/ttf", ".png": "image/png", ".json": "application/json",
}

// isSandboxPage reports whether path is /sandboxes/<id>.
func isSandboxPage(path string) bool {
	id, ok := strings.CutPrefix(path, "/sandboxes/")
	return ok && statedir.ValidID(id)
}

// forward passes one call of a signed-in page on to the daemon.
func (s *server) forward(w http.ResponseWriter, r *http.Request) {
	// Sign-in codes are asked for over the socket, by the command line. A
	// page, however it got its session, cannot make or spend one.
	// A path is passed on as it is, so one that climbs is not passed on.
	if strings.HasPrefix(r.URL.Path, "/api/"+version.API+"/web") || strings.Contains(r.URL.Path, "..") {
		writeError(w, http.StatusNotFound, api.CodeNotFound, "no such route")
		return
	}
	limit := int64(maxBody)
	if strings.HasSuffix(r.URL.Path, "/messages") {
		limit = maxMessageBody // a message may carry images
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	if strings.HasSuffix(r.URL.Path, "/events") {
		// A page that follows a sandbox is connected for as long as the
		// stream is open.
		s.streams.Add(1)
		defer func() {
			s.streams.Add(-1)
			s.lastActive.Store(s.now().UnixNano())
		}()
	}
	s.proxy.ServeHTTP(w, r)
}

// signin spends the code a browser arrived with. A good code becomes a
// session cookie and a redirect, so the code does not stay in the address
// bar.
func (s *server) signin(w http.ResponseWriter, r *http.Request) {
	code := r.URL.Query().Get("code")
	const again = "Run groundstop web start again for a fresh sign-in link."
	if len(code) < 16 || len(code) > 128 {
		s.notice(w, http.StatusForbidden, "Sign-in link not valid", again)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	redeemed, err := s.daemon.Redeem(ctx, code)
	if errors.Is(err, client.ErrNotRunning) {
		s.notice(w, http.StatusBadGateway, "The daemon is not running", "Start it with groundstop start, then run groundstop web start again.")
		return
	}
	if err != nil {
		// Unknown, expired or already used: the answer is the same.
		s.notice(w, http.StatusForbidden, "Sign-in link not valid", "It was used already, or is older than a minute. "+again)
		return
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		s.notice(w, http.StatusInternalServerError, "Sign-in failed", "The system gave no random numbers.")
		return
	}
	token := base64.RawURLEncoding.EncodeToString(raw[:])
	now := s.now()
	s.mu.Lock()
	for key, made := range s.sessions {
		if now.Sub(made) >= s.opt.Config.SessionLifetime {
			delete(s.sessions, key)
		}
	}
	for len(s.sessions) >= maxSessions {
		var oldest [sha256.Size]byte
		var at time.Time
		for key, made := range s.sessions {
			if at.IsZero() || made.Before(at) {
				oldest, at = key, made
			}
		}
		delete(s.sessions, oldest)
	}
	s.sessions[sha256.Sum256([]byte(token))] = now
	s.mu.Unlock()
	s.lastActive.Store(now.UnixNano())

	// HttpOnly: no script in the page can read it. SameSite=Strict: no
	// other site can send it. No expiry date: the browser drops it when it
	// closes.
	http.SetCookie(w, &http.Cookie{Name: s.cookie, Value: token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
	target := "/"
	if statedir.ValidID(redeemed.Sandbox) {
		target = "/sandboxes/" + redeemed.Sandbox
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

// session finds the session a request belongs to.
func (s *server) session(r *http.Request) ([sha256.Size]byte, bool) {
	c, err := r.Cookie(s.cookie)
	if err != nil || c.Value == "" {
		return [sha256.Size]byte{}, false
	}
	key := sha256.Sum256([]byte(c.Value))
	s.mu.Lock()
	defer s.mu.Unlock()
	made, ok := s.sessions[key]
	if !ok {
		return key, false
	}
	if s.now().Sub(made) >= s.opt.Config.SessionLifetime {
		delete(s.sessions, key)
		return key, false
	}
	return key, true
}

func (s *server) file(w http.ResponseWriter, name, contentType string) {
	b, err := web.ReadFile("web/" + name)
	if err != nil {
		s.notice(w, http.StatusNotFound, "Not found", "The web app has no page at this address.")
		return
	}
	w.Header().Set("Content-Type", contentType)
	_, _ = w.Write(b)
}

// notice is a page that stands by itself: it loads nothing, so it can be
// shown to a browser that is not signed in.
func (s *server) notice(w http.ResponseWriter, status int, title, text string) {
	w.Header().Set("Content-Security-Policy", "default-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	fmt.Fprintf(w, `<!doctype html>
<html lang="en">
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="color-scheme" content="light dark">
<title>Groundstop: %[1]s</title>
<h1>%[1]s</h1>
<p>%[2]s</p>
<p>To sign this browser in, run this in a terminal:</p>
<pre>groundstop web start</pre>
`, html.EscapeString(title), html.EscapeString(text))
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, api.ErrorBody{Error: &api.Error{Code: code, Message: message}})
}
