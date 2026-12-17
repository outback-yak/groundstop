package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/cli"
	"github.com/outback-yak/groundstop/internal/webapp"
)

// config writes the host configuration before a daemon starts. The tests
// let the system pick the web app's port, so they never meet a real web app.
func (h *harness) config(content string) {
	h.t.Helper()
	if err := os.MkdirAll(h.layout.Root, 0o700); err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(h.layout.ConfigFile(), []byte(content), 0o600); err != nil {
		h.t.Fatal(err)
	}
}

// signinURL asks for a sign-in address the way a script would.
func (h *harness) signinURL(args ...string) api.Signin {
	h.t.Helper()
	stdout, stderr, code := h.cli(append([]string{"web", "start", "--print", "--json"}, args...)...)
	if code != cli.ExitOK {
		h.t.Fatalf("web start --print %v exited %d: %s%s", args, code, stdout, stderr)
	}
	return decode[api.Signin](h.t, stdout)
}

// browser is an HTTP client that follows no redirect and keeps no cookie,
// so a test sends exactly what it means to.
type browser struct {
	t *testing.T
	c *http.Client
}

func newBrowser(t *testing.T) *browser {
	return &browser{t: t, c: &http.Client{
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

type answer struct {
	status int
	header http.Header
	body   string
}

func (b *browser) do(method, address string, header map[string]string) answer {
	b.t.Helper()
	req, err := http.NewRequest(method, address, nil)
	if err != nil {
		b.t.Fatal(err)
	}
	for k, v := range header {
		if k == "Host" {
			req.Host = v
		} else {
			req.Header.Set(k, v)
		}
	}
	resp, err := b.c.Do(req)
	if err != nil {
		b.t.Fatalf("%s %s: %v", method, address, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return answer{resp.StatusCode, resp.Header, string(body)}
}

// The web app is signed in with a one-use code that becomes a session cookie,
// and gives nothing to a request that does not come from its own page
// (SPEC 13.1, threat model B6).
func TestWebSignIn(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.config("[web]\nport = 0\n")
	h.startDaemon("--driver", "fake")
	sb := h.start(h.project(""))
	b := newBrowser(t)

	signin := h.signinURL()
	u, err := url.Parse(signin.URL)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.Path != "/signin" || signin.ExpiresIn != 60 {
		t.Fatalf("sign-in address %q (%+v)", signin.URL, signin)
	}
	// 32 bytes from the system's generator, written as text.
	if code := u.Query().Get("code"); len(code) != 43 {
		t.Fatalf("sign-in code %q", code)
	}
	if signin.Web != "http://"+u.Host+"/" {
		t.Fatalf("web app address %q", signin.Web)
	}
	base := strings.TrimSuffix(signin.Web, "/")
	origin := base

	// Before signing in, nothing is served: no page, no script, no API.
	for _, path := range []string{"/", "/assets/app.js", "/api/v1/sandboxes", "/api/version"} {
		if a := b.do("GET", base+path, nil); a.status != http.StatusUnauthorized || strings.Contains(a.body, sb.ID) {
			t.Errorf("GET %s without a session: %d", path, a.status)
		}
	}
	if a := b.do("GET", base+"/", nil); !strings.Contains(a.body, "groundstop web start") {
		t.Errorf("the signed-out page does not say how to sign in:\n%s", a.body)
	}

	// The code is redeemed once. The answer is a cookie and a redirect, so
	// the code does not stay in the address bar.
	a := b.do("GET", signin.URL, nil)
	if a.status != http.StatusSeeOther || a.header.Get("Location") != "/" {
		t.Fatalf("sign-in: %d, Location %q\n%s", a.status, a.header.Get("Location"), a.body)
	}
	setCookie := a.header.Get("Set-Cookie")
	lower := strings.ToLower(setCookie)
	if !strings.Contains(lower, "httponly") || !strings.Contains(lower, "samesite=strict") || !strings.Contains(lower, "path=/") {
		t.Errorf("the session cookie is not HttpOnly and SameSite=Strict: %s", setCookie)
	}
	// No expiry date, so the browser drops it when it closes.
	if strings.Contains(lower, "expires=") || strings.Contains(lower, "max-age") {
		t.Errorf("the session cookie outlives the browser session: %s", setCookie)
	}
	cookie := strings.SplitN(setCookie, ";", 2)[0]
	if name, value, _ := strings.Cut(cookie, "="); name != "groundstop_"+u.Port() || len(value) != 43 {
		t.Fatalf("session cookie %q", cookie)
	}
	session := map[string]string{"Cookie": cookie}

	// A code that is used, unknown or malformed is refused, and the page
	// says what to run.
	for _, address := range []string{signin.URL, base + "/signin?code=" + strings.Repeat("A", 43), base + "/signin?code=x", base + "/signin"} {
		a := b.do("GET", address, nil)
		if a.status != http.StatusForbidden || a.header.Get("Set-Cookie") != "" || !strings.Contains(a.body, "groundstop web start") {
			t.Errorf("GET %s: %d, cookie %q", address, a.status, a.header.Get("Set-Cookie"))
		}
	}

	// Signed in: the page, its files and the API, every one with a content
	// security policy.
	for path, want := range map[string]string{
		"/":                          "<title>Groundstop</title>",
		"/new":                       "<title>Groundstop</title>",
		"/sandboxes/" + sb.ID:        "<title>Groundstop</title>",
		"/assets/app.js":             "use strict",
		"/assets/app.css":            "--ground",
		"/assets/mark.svg":           "<svg",
		"/api/v1/sandboxes":          sb.ID,
		"/api/v1/sandboxes/" + sb.ID: `"project"`,
		"/api/version":               `"api":"v1"`,
		"/api/session":               `"expires"`,
	} {
		a := b.do("GET", base+path, session)
		policy := a.header.Get("Content-Security-Policy")
		if a.status != http.StatusOK || !strings.Contains(a.body, want) {
			t.Errorf("GET %s signed in: %d\n%.200s", path, a.status, a.body)
		}
		if !strings.Contains(policy, "default-src 'none'") || !strings.Contains(policy, "frame-ancestors 'none'") || a.header.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("GET %s: headers %v", path, a.header)
		}
	}
	// The page holds no script or style of its own: the policy would not
	// run it.
	if a := b.do("GET", base+"/", session); strings.Contains(a.body, "<style") || strings.Contains(a.body, "onclick=") || strings.Count(a.body, "<script") != strings.Count(a.body, "<script src=\"/assets/") {
		t.Errorf("the page carries inline script or style")
	}
	// The event stream passes through as it is.
	if a := b.do("GET", base+"/api/v1/sandboxes/"+sb.ID+"/events?after=0&follow=false", session); a.status != http.StatusOK ||
		a.header.Get("Content-Type") != "text/event-stream" || !strings.HasPrefix(a.body, "id: 1\nevent: sandbox.state\n") {
		t.Errorf("event stream through the web app: %d %q", a.status, a.header.Get("Content-Type"))
	}

	// Host must be the helper's own address: a renamed address reaches
	// nothing, signed in or not, the sign-in included.
	fresh := h.signinURL()
	for _, host := range []string{"evil.example:" + u.Port(), "evil.example", "127.0.0.1", "127.0.0.1:1", "localhost"} {
		for _, address := range []string{base + "/", base + "/api/v1/sandboxes", fresh.URL} {
			if a := b.do("GET", address, map[string]string{"Cookie": cookie, "Host": host}); a.status != http.StatusForbidden {
				t.Errorf("GET %s with Host %q: %d", address, host, a.status)
			}
		}
	}
	if a := b.do("GET", base+"/api/version", map[string]string{"Cookie": cookie, "Host": "localhost:" + u.Port()}); a.status != http.StatusOK {
		t.Errorf("Host localhost:<port> was refused: %d", a.status)
	}
	// The refused sign-ins above did not spend the code.
	if a := b.do("GET", fresh.URL, nil); a.status != http.StatusSeeOther {
		t.Errorf("a sign-in refused for its Host spent the code: %d", a.status)
	}

	// A request from another origin is refused even with the cookie.
	stop := base + "/api/v1/sandboxes/" + sb.ID + "/stop"
	for name, header := range map[string]map[string]string{
		"no Origin":           {"Cookie": cookie},
		"another site":        {"Cookie": cookie, "Origin": "https://evil.example"},
		"another local port":  {"Cookie": cookie, "Origin": "http://127.0.0.1:1"},
		"the other host name": {"Cookie": cookie, "Origin": "http://localhost:" + u.Port()},
		"cross-site fetch":    {"Cookie": cookie, "Origin": origin, "Sec-Fetch-Site": "cross-site"},
		"same-site fetch":     {"Cookie": cookie, "Origin": origin, "Sec-Fetch-Site": "same-site"},
		"no session":          {"Origin": origin},
	} {
		if a := b.do("POST", stop, header); a.status != http.StatusForbidden && a.status != http.StatusUnauthorized {
			t.Errorf("POST stop with %s: %d %s", name, a.status, a.body)
		}
	}
	for name, header := range map[string]map[string]string{
		"another site":     {"Cookie": cookie, "Origin": "https://evil.example"},
		"cross-site fetch": {"Cookie": cookie, "Sec-Fetch-Site": "cross-site"},
		"same-site fetch":  {"Cookie": cookie, "Sec-Fetch-Site": "same-site"},
	} {
		if a := b.do("GET", base+"/api/v1/sandboxes", header); a.status != http.StatusForbidden {
			t.Errorf("GET sandboxes with %s: %d", name, a.status)
		}
	}
	if got := h.get(sb.ID); got.Machine != "running" {
		t.Fatalf("a refused request stopped the sandbox: %+v", got)
	}
	// A page cannot make or spend sign-in codes, whatever session it has.
	own := map[string]string{"Cookie": cookie, "Origin": origin, "Sec-Fetch-Site": "same-origin"}
	for _, path := range []string{"/api/v1/web/signin", "/api/v1/web/redeem", "/api/v1/sandboxes/../web/signin", "/api/v1/sandboxes/%2e%2e/web/signin"} {
		if a := b.do("POST", base+path, own); a.status != http.StatusNotFound {
			t.Errorf("POST %s through the web app: %d %s", path, a.status, a.body)
		}
	}
	// A page cannot add a provider, which can name a command this computer
	// runs: that comes from the command line only. Listing them goes through.
	if a := b.do("POST", base+"/api/v1/providers", own); a.status != http.StatusForbidden || !strings.Contains(a.body, api.CodeCommandLineOnly) {
		t.Errorf("POST providers through the web app: %d %s", a.status, a.body)
	}
	if a := b.do("POST", base+"/api/v1/providers", map[string]string{"Cookie": cookie, "Origin": origin, "Sec-Fetch-Site": "same-origin", api.HeaderVia: ""}); a.status != http.StatusForbidden {
		t.Errorf("POST providers through the web app with the header emptied: %d %s", a.status, a.body)
	}
	if a := b.do("GET", base+"/api/v1/providers", own); a.status != http.StatusOK {
		t.Errorf("GET providers through the web app: %d %s", a.status, a.body)
	}
	// The page's own request goes through.
	if a := b.do("POST", stop, own); a.status != http.StatusOK || !strings.Contains(a.body, `"state":"stopped"`) {
		t.Fatalf("POST stop from the web app's own page: %d %s", a.status, a.body)
	}
	if a := b.do("POST", base+"/api/v1/sandboxes/"+sb.ID+"/start", own); a.status != http.StatusOK || !strings.Contains(a.body, `"machine":"running"`) {
		t.Fatalf("POST start from the web app's own page: %d %s", a.status, a.body)
	}

	// open <id> opens at that sandbox; open hands the address to the browser.
	at := h.signinURL(sb.ID)
	if a := b.do("GET", at.URL, nil); a.status != http.StatusSeeOther || a.header.Get("Location") != "/sandboxes/"+sb.ID || at.Sandbox != sb.ID {
		t.Errorf("web start <sandbox>: %d, Location %q", a.status, a.header.Get("Location"))
	}
	if stdout, _, code := h.cli("web", "start", "000000000000", "--json"); code != cli.ExitFailure || decode[api.ErrorBody](t, stdout).Error.Code != api.CodeNotFound {
		t.Errorf("web start at a missing sandbox: exit %d, %s", code, stdout)
	}
	stdout, _, code := h.cli("web", "start", "--json")
	opened := decode[api.WebStarted](t, stdout)
	handed, _ := os.ReadFile(filepath.Join(h.base, "opened.txt"))
	if code != cli.ExitOK || !opened.Opened || opened.Web != signin.Web || strings.Contains(stdout, "code=") ||
		!strings.HasPrefix(string(handed), base+"/signin?code=") {
		t.Fatalf("web start: exit %d, %s, handed to the browser: %s", code, stdout, handed)
	}
	if a := b.do("GET", strings.TrimSpace(string(handed)), nil); a.status != http.StatusSeeOther {
		t.Errorf("the address open handed to the browser does not sign in: %d", a.status)
	}

	// Signing out ends that session and no other.
	second := strings.SplitN(b.do("GET", h.signinURL().URL, nil).header.Get("Set-Cookie"), ";", 2)[0]
	if a := b.do("POST", base+"/signout", own); a.status != http.StatusNoContent {
		t.Fatalf("sign out: %d", a.status)
	}
	if a := b.do("GET", base+"/api/v1/sandboxes", session); a.status != http.StatusUnauthorized {
		t.Errorf("a signed-out session still works: %d", a.status)
	}
	if a := b.do("GET", base+"/api/v1/sandboxes", map[string]string{"Cookie": second}); a.status != http.StatusOK {
		t.Errorf("signing one session out ended another: %d", a.status)
	}

	// web stop ends every session: sessions live in the helper's memory,
	// so the next helper knows none of them.
	info, err := webapp.ReadInfo(h.layout)
	if err != nil {
		t.Fatal(err)
	}
	if stdout, _, code := h.cli("web", "stop", "--json"); code != cli.ExitOK || !decode[api.WebStopped](t, stdout).Stopped {
		t.Fatalf("web stop: exit %d, %s", code, stdout)
	}
	if webapp.Running(h.layout) || pidAlive(info.PID) {
		t.Fatal("web stop left the helper running")
	}
	if _, err := os.Stat(h.layout.WebFile()); err == nil {
		t.Error("the stopped helper left its web.json")
	}
	again := h.signinURL()
	if webapp.Running(h.layout) == false {
		t.Fatal("a sign-in did not start the helper again")
	}
	next := strings.TrimSuffix(again.Web, "/")
	if a := b.do("GET", next+"/api/v1/sandboxes", map[string]string{"Cookie": "groundstop_" + strings.TrimPrefix(next, "http://127.0.0.1:") + "=" + strings.SplitN(second, "=", 2)[1]}); a.status != http.StatusUnauthorized {
		t.Errorf("a session survived web stop: %d", a.status)
	}

	// The daemon itself still has no TCP listener: the helper is the only
	// thing a browser can reach, and it outlives a stopped daemon.
	h.stopDaemon()
	cookie3 := strings.SplitN(b.do("GET", again.URL, nil).header.Get("Set-Cookie"), ";", 2)[0]
	if cookie3 != "" {
		t.Error("a sign-in code was redeemed with no daemon to ask")
	}
	if a := b.do("GET", next+"/signin?code="+strings.Repeat("B", 43), nil); a.status != http.StatusBadGateway || !strings.Contains(a.body, "groundstop start") {
		t.Errorf("sign-in with the daemon stopped: %d\n%s", a.status, a.body)
	}
	var eb api.ErrorBody
	if a := b.do("GET", next+"/api/v1/sandboxes", map[string]string{"Cookie": "x=y"}); json.Unmarshal([]byte(a.body), &eb) != nil || eb.Error == nil || eb.Error.Code != "signed_out" {
		t.Errorf("the API without a session does not answer with an error body: %d %s", a.status, a.body)
	}
}

// open with no identifier opens at the sandbox "groundstop" alone would
// carry on with: the most recently active one of this folder's project.
func TestWebStartPicksTheProjectsSandbox(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.config("[web]\nport = 0\n")
	h.startDaemon("--driver", "fake")

	project := h.project("")
	if err := os.MkdirAll(filepath.Join(project, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	inside := filepath.Join(project, "src", "deep")
	if err := os.MkdirAll(inside, 0o755); err != nil {
		t.Fatal(err)
	}
	h.writeFile(project, "name = \"picked\"\n")
	other := h.start(h.project(""))
	first := h.start(project)
	time.Sleep(1100 * time.Millisecond) // activity is told apart by the time of the last event
	second := h.start(project)

	open := func(dir string) api.WebStarted {
		t.Helper()
		stdout, stderr, code := h.cliIn("", dir, "web", "start", "--json")
		if code != cli.ExitOK {
			t.Fatalf("web start in %s exited %d: %s%s", dir, code, stdout, stderr)
		}
		return decode[api.WebStarted](t, stdout)
	}
	// From anywhere inside the repository, the project's latest sandbox.
	for _, dir := range []string{project, inside} {
		if got := open(dir); got.Sandbox != second.ID {
			t.Errorf("web start in %s opened at %q, want the latest sandbox %s (the earlier one is %s)", dir, got.Sandbox, second.ID, first.ID)
		}
	}
	// The API lists a project's sandboxes most recently active first, and
	// never another project's.
	list, err := h.cl.ListProject(context.Background(), inside+"/../..")
	if err != nil || len(list) != 2 || list[0].ID != second.ID || list[1].ID != first.ID || list[0].Project == "" {
		t.Fatalf("sandboxes of the project: %+v, %v (the other project's is %s)", list, err, other.ID)
	}
	// A folder with no sandbox opens the overview.
	if got := open(t.TempDir()); got.Sandbox != "" || !got.Opened {
		t.Errorf("web start in a folder with no sandbox: %+v", got)
	}
}

// The helper stops by itself when no page has been connected for the idle
// timeout, and a sign-in starts it again.
func TestWebAppStopsWhenIdle(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.config("[web]\nport = 0\nidle_timeout = \"1s\"\n")
	h.startDaemon()

	signin := h.signinURL()
	if !webapp.Running(h.layout) {
		t.Fatal("a sign-in did not start the helper")
	}
	b := newBrowser(t)
	cookie := strings.SplitN(b.do("GET", signin.URL, nil).header.Get("Set-Cookie"), ";", 2)[0]
	base := strings.TrimSuffix(signin.Web, "/")
	// A connected page keeps it: asking every 200 ms for 2 s outlasts the
	// 1 s timeout.
	for i := 0; i < 10; i++ {
		if a := b.do("GET", base+"/api/version", map[string]string{"Cookie": cookie}); a.status != http.StatusOK {
			t.Fatalf("the helper stopped under a connected page: %d", a.status)
		}
		time.Sleep(200 * time.Millisecond)
	}
	h.eventually("the idle helper to stop", func() bool { return !webapp.Running(h.layout) })
	if _, err := os.Stat(h.layout.WebFile()); err == nil {
		t.Error("the helper that stopped left its web.json")
	}
	if h.signinURL(); !webapp.Running(h.layout) {
		t.Fatal("a sign-in did not start the helper again")
	}

	// A configuration the helper cannot use is reported, not ignored.
	if _, _, code := h.cli("web", "stop"); code != cli.ExitOK {
		t.Fatalf("web stop exited %d", code)
	}
	h.config("[web]\nprot = 1\n")
	stdout, _, code := h.cli("web", "start", "--print", "--json")
	if body := decode[api.ErrorBody](t, stdout); code != cli.ExitFailure || body.Error.Code != api.CodeWebUnavailable || !strings.Contains(body.Error.Message, "web.prot") {
		t.Errorf("web start with a broken configuration: exit %d, %s", code, stdout)
	}
}
