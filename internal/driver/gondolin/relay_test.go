package gondolin

import (
	"bufio"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/outback-yak/groundstop/internal/driver"
	"github.com/outback-yak/groundstop/internal/gateway"
)

// The relay makes a sandbox's model calls: only with its token, only the two
// calls, with a checked body sent whole and with its length, and the answer
// passed back as it streams.
func TestRelay(t *testing.T) {
	type seen struct {
		path, body string
		length     int64
		chunked    bool
		headers    http.Header
	}
	var mu sync.Mutex
	var calls []seen
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		calls = append(calls, seen{r.URL.Path, string(body), r.ContentLength, len(r.TransferEncoding) > 0, r.Header.Clone()})
		mu.Unlock()
		if r.Method == http.MethodGet {
			io.WriteString(w, `{"data":[]}`)
			return
		}
		// An answer in two pieces with a pause between: the first must
		// reach the guest before the second is written.
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: one\n\n")
		w.(http.Flusher).Flush()
		time.Sleep(300 * time.Millisecond)
		io.WriteString(w, "data: two\n\n")
	}))
	defer model.Close()

	type record struct {
		allowed bool
		reason  string
		url     string
	}
	var records []record
	m := &machine{cfg: driver.Config{OnRequest: func(allowed, _ bool, reason, _, url string) {
		mu.Lock()
		records = append(records, record{allowed, reason, url})
		mu.Unlock()
	}}}
	m.net.Mode = gateway.Sealed
	rl, err := startRelay(m, model.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer rl.close()

	send := func(method, path, body, token string, chunked bool) *http.Response {
		t.Helper()
		var rd io.Reader
		if body != "" {
			rd = strings.NewReader(body)
			if chunked {
				rd = io.MultiReader(strings.NewReader(body)) // no length known: sent in chunks
			}
		}
		req, _ := http.NewRequest(method, rl.base()+path, rd)
		if token != "" {
			req.Header.Set(relayTokenHeader, token)
		}
		req.Header.Set(relayGuestURL, "http://model.gateway"+path)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	text := func(resp *http.Response) string {
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return string(b)
	}

	// Without the token, or with another one, nothing is called.
	for _, token := range []string{"", "not-the-token"} {
		if resp := send("POST", "/v1/chat/completions", `{"messages":[]}`, token, false); resp.StatusCode != http.StatusForbidden {
			t.Errorf("token %q: %d", token, resp.StatusCode)
		}
	}
	// Only the two calls.
	if resp := send("GET", "/slots", "", rl.token, false); resp.StatusCode != http.StatusForbidden || !strings.Contains(text(resp), "Blocked by the sandbox's network policy (mode: sealed)") {
		t.Errorf("another path was not refused")
	}
	// A body that fails the check is refused with the gateway's words.
	link := `{"messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"http://example.com/x.png"}}]}]}`
	if resp := send("POST", "/v1/chat/completions", link, rl.token, false); resp.StatusCode != http.StatusBadRequest || !strings.Contains(text(resp), "inline") {
		t.Errorf("a media link was not refused")
	}
	// A body over the limit is refused, even one sent in chunks.
	huge := `{"messages":[{"role":"user","content":"` + strings.Repeat("a", gateway.MaxModelBody) + `"}]}`
	if resp := send("POST", "/v1/chat/completions", huge, rl.token, true); resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("a body over the limit: %d", resp.StatusCode)
	}
	mu.Lock()
	reached := len(calls)
	mu.Unlock()
	if reached != 0 {
		t.Fatalf("refused calls reached the model server: %d", reached)
	}

	// A good call, sent in chunks with a slot field: the server gets the
	// checked body whole, with its length, without the slot or the relay's
	// headers; and the answer streams.
	big := `{"id_slot":3,"messages":[{"role":"user","content":"` + strings.Repeat("b", 5<<20) + `"}],"stream":true}`
	resp := send("POST", "/v1/chat/completions?x=1", big, rl.token, true)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("a good call: %d %s", resp.StatusCode, text(resp))
	}
	start := time.Now()
	line, _ := bufio.NewReader(resp.Body).ReadString('\n')
	if line != "data: one\n" || time.Since(start) > 250*time.Millisecond {
		t.Errorf("the first piece of the answer: %q after %v; it must not wait for the rest", line, time.Since(start))
	}
	resp.Body.Close()
	mu.Lock()
	got := calls[0]
	mu.Unlock()
	if got.chunked || got.length != int64(len(got.body)) || got.path != "/v1/chat/completions" {
		t.Errorf("the model server got: chunked %v, length %d of %d, path %s", got.chunked, got.length, len(got.body), got.path)
	}
	if strings.Contains(got.body, "id_slot") || !strings.Contains(got.body, strings.Repeat("b", 1000)) {
		t.Errorf("the body was not the checked one")
	}
	for name := range got.headers {
		if strings.HasPrefix(name, relayHeaderPrefix) {
			t.Errorf("the relay's header %s reached the model server", name)
		}
	}
	if resp := send("GET", "/v1/models", "", rl.token, false); resp.StatusCode != http.StatusOK {
		t.Errorf("the model list: %d", resp.StatusCode)
	}

	// Every call that came with the token is recorded once, with its outcome
	// and the guest's address.
	mu.Lock()
	defer mu.Unlock()
	if len(records) != 5 {
		t.Fatalf("records: %+v", records)
	}
	for i, want := range []bool{false, false, false, true, true} {
		if records[i].allowed != want || !strings.HasPrefix(records[i].url, "http://model.gateway/") {
			t.Errorf("record %d: %+v", i, records[i])
		}
	}
}

// A sandbox's model calls are bounded in number and in the bytes of the
// requests they keep in memory: the relay reads every body whole, and a
// guest can make many calls at once. A call over a bound is refused with
// 429 and recorded, and it fits again when another has ended.
func TestRelayBounds(t *testing.T) {
	release := make(chan struct{})
	var mu sync.Mutex
	reached := 0
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		mu.Lock()
		reached++
		mu.Unlock()
		<-release
		io.WriteString(w, `{"ok":true}`)
	}))
	defer model.Close()
	var refused []string
	m := &machine{cfg: driver.Config{OnRequest: func(allowed, _ bool, reason, _, _ string) {
		if !allowed {
			mu.Lock()
			refused = append(refused, reason)
			mu.Unlock()
		}
	}}}
	m.net.Mode = gateway.Sealed
	rl, err := startRelay(m, model.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer rl.close()
	rl.calls = make(chan struct{}, 2)
	rl.maxBytes = 300 << 10

	call := func(size int) (int, string) {
		body := `{"messages":[{"role":"user","content":"` + strings.Repeat("c", size) + `"}]}`
		req, _ := http.NewRequest("POST", rl.base()+"/v1/chat/completions", io.MultiReader(strings.NewReader(body)))
		req.Header.Set(relayTokenHeader, rl.token)
		req.Header.Set(relayGuestURL, "http://model.gateway/v1/chat/completions")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0, err.Error()
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	waiting := func(n int) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			mu.Lock()
			got := reached
			mu.Unlock()
			if got == n {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%d calls reached the model server, want %d", got, n)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	// A call's place and bytes are given back when its handler returns,
	// which can be a moment after its answer has arrived.
	settled := func() {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			rl.mu.Lock()
			held := rl.held
			rl.mu.Unlock()
			if held == 0 && len(rl.calls) == 0 {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("after every call ended: %d bytes held, %d calls counted", held, len(rl.calls))
			}
		}
	}
	type result struct {
		status int
		text   string
	}
	done := make(chan result, 4)
	inFlight := func(size int) {
		go func() { s, text := call(size); done <- result{s, text} }()
	}

	// Two calls wait on the model. A third is over the number.
	inFlight(10)
	inFlight(10)
	waiting(2)
	if status, text := call(10); status != http.StatusTooManyRequests || !strings.Contains(text, "more than 2 model calls at a time") {
		t.Errorf("a third call: %d %s", status, text)
	}
	release <- struct{}{}
	release <- struct{}{}
	for i := 0; i < 2; i++ {
		if r := <-done; r.status != http.StatusOK {
			t.Errorf("a call within the bounds: %d %s", r.status, r.text)
		}
	}

	settled()

	// One call holds 200 KiB of the 300. A second of that size does not
	// fit beside it, and does once the first has ended.
	inFlight(200 << 10)
	waiting(3)
	if status, text := call(200 << 10); status != http.StatusTooManyRequests || !strings.Contains(text, "hold more than 0 MiB") {
		t.Errorf("a body over the bytes: %d %s", status, text)
	}
	release <- struct{}{}
	if r := <-done; r.status != http.StatusOK {
		t.Errorf("the call that held the bytes: %d %s", r.status, r.text)
	}
	settled()
	inFlight(200 << 10)
	waiting(4)
	release <- struct{}{}
	if r := <-done; r.status != http.StatusOK {
		t.Errorf("the same body, alone: %d %s", r.status, r.text)
	}
	settled()
	mu.Lock()
	defer mu.Unlock()
	if len(refused) != 2 || reached != 4 {
		t.Errorf("recorded refusals %v, calls at the model server %d", refused, reached)
	}
}
