package gondolin

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	stdnet "net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/outback-yak/groundstop/internal/gateway"
)

// The relay makes a sandbox's model calls on the host.
//
// gondolind decides nothing itself: it asks decide about every request of
// the guest. A model call is sent on to the relay, with its body as the
// guest wrote it, and the relay does the rest: it reads the body, checks it
// with package gateway, and makes the call to the model provider with the
// body it checked, whole and with its length, so that every model server
// can read it (Splash, for one, refuses a body sent in chunks). The answer
// goes back as the provider sends it, token by token.
//
// Handing gondolind a checked body instead does not work for a large one:
// a body is either part of the decision, which is at most a few MiB, or a
// stream whose length gondolind is not told, which it sends on in chunks.
//
// The relay listens on the host's loopback, where only processes of this
// computer reach it; the guest reaches it only through decide, which never
// lets the guest name a host address. Each relay has a token of its own,
// which decide puts on every call it sends and the relay asks for, so that
// nothing else on this computer can make calls in a sandbox's name.
type relay struct {
	m        *machine
	ln       stdnet.Listener
	srv      *http.Server
	token    string
	upstream *url.URL
	proxy    *httputil.ReverseProxy

	// calls holds one place for every model call in flight, and held counts
	// the bytes of the request bodies those calls keep in memory. Both are
	// bounded: a body is read whole before it is checked, and a guest may
	// make many calls at once.
	calls    chan struct{}
	maxBytes int64
	mu       sync.Mutex
	held     int64
}

// What one sandbox's model calls may take of the supervisor at a time. A
// model serves a handful of calls at once, and an agent with its helpers
// makes about as many; 32 is far from either. The bytes are two bodies of
// the largest size, so that one such call always fits beside ordinary ones.
const (
	maxRelayCalls = 32
	maxRelayBytes = 2 * gateway.MaxModelBody
)

var errRelayFull = errors.New("the bodies of the sandbox's model calls hold too much memory at a time")

// take counts n more bytes of request bodies, and refuses when that is
// more than the relay may hold.
func (r *relay) take(n int64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.held+n > r.maxBytes {
		return false
	}
	r.held += n
	return true
}

func (r *relay) give(n int64) {
	r.mu.Lock()
	r.held -= n
	r.mu.Unlock()
}

// counted reads a request body and counts what it reads against the
// relay's bytes.
type counted struct {
	src   io.Reader
	r     *relay
	taken int64
}

func (c *counted) Read(p []byte) (int, error) {
	n, err := c.src.Read(p)
	if n > 0 {
		if !c.r.take(int64(n)) {
			return 0, errRelayFull
		}
		c.taken += int64(n)
	}
	return n, err
}

// The relay's own headers. decide sets them on the call it sends; the
// relay takes them off before the call goes on. A guest's headers of these
// names are dropped by decide.
const (
	relayHeaderPrefix = "X-Groundstop-"
	relayTokenHeader  = "X-Groundstop-Relay"
	relayGuestURL     = "X-Groundstop-Guest-Url"
	// relayHost is where the relay listens.
	relayHost = "127.0.0.1"
)

// startRelay starts the relay of a machine, for the provider at upstream
// ("http://host:port").
func startRelay(m *machine, upstream string) (*relay, error) {
	up, err := url.Parse(upstream)
	if err != nil || up.Host == "" {
		return nil, fmt.Errorf("the model provider's address %q cannot be read", upstream)
	}
	token := make([]byte, 24)
	if _, err := rand.Read(token); err != nil {
		return nil, err
	}
	ln, err := stdnet.Listen("tcp", stdnet.JoinHostPort(relayHost, "0"))
	if err != nil {
		return nil, fmt.Errorf("start the model relay: %w", err)
	}
	r := &relay{m: m, ln: ln, token: hex.EncodeToString(token), upstream: up, calls: make(chan struct{}, maxRelayCalls), maxBytes: maxRelayBytes}
	r.proxy = &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(up)
			pr.Out.Host = up.Host
			for name := range pr.Out.Header {
				if strings.HasPrefix(http.CanonicalHeaderKey(name), relayHeaderPrefix) {
					pr.Out.Header.Del(name)
				}
			}
		},
		Transport: &http.Transport{
			Proxy:               nil, // the provider is on this computer: never through a proxy of the environment
			DialContext:         (&stdnet.Dialer{Timeout: 10 * time.Second}).DialContext,
			MaxIdleConnsPerHost: 4,
			IdleConnTimeout:     90 * time.Second,
			// A model may think for minutes before the first byte of its
			// answer. A call ends when the guest gives up on it.
		},
		FlushInterval: -1, // every token as it comes
		ErrorHandler: func(w http.ResponseWriter, req *http.Request, err error) {
			if errors.Is(err, context.Canceled) {
				return // the guest went away
			}
			r.fail(w, http.StatusBadGateway, "the model provider could not be reached: "+err.Error())
		},
	}
	r.srv = &http.Server{Handler: r, ReadHeaderTimeout: 30 * time.Second, ErrorLog: nil}
	go func() { _ = r.srv.Serve(ln) }()
	return r, nil
}

// base is where decide sends model calls.
func (r *relay) base() string { return "http://" + r.ln.Addr().String() }

// close stops the relay and ends the calls it is making.
func (r *relay) close() { _ = r.srv.Close() }

func (r *relay) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if subtle.ConstantTimeCompare([]byte(req.Header.Get(relayTokenHeader)), []byte(r.token)) != 1 {
		http.Error(w, "not a model call of this sandbox", http.StatusForbidden)
		return
	}
	guestURL := req.Header.Get(relayGuestURL)
	// decide sent only the two model calls; this is the same fence again.
	call := req.Method + " " + req.URL.Path
	if call != "POST /v1/chat/completions" && call != "GET /v1/models" {
		r.refuse(w, req, guestURL, http.StatusForbidden, "the model answers only POST /v1/chat/completions and GET /v1/models")
		return
	}
	select {
	case r.calls <- struct{}{}:
		defer func() { <-r.calls }()
	default:
		r.refuse(w, req, guestURL, http.StatusTooManyRequests, fmt.Sprintf("the sandbox makes more than %d model calls at a time", cap(r.calls)))
		return
	}
	if req.Method == http.MethodPost {
		body := &counted{src: http.MaxBytesReader(w, req.Body, gateway.MaxModelBody), r: r}
		// The body stays in memory until the call has ended.
		defer func() { r.give(body.taken) }()
		raw, err := io.ReadAll(body)
		var tooLarge *http.MaxBytesError
		switch {
		case errors.Is(err, errRelayFull):
			r.refuse(w, req, guestURL, http.StatusTooManyRequests, fmt.Sprintf("the sandbox's model calls hold more than %d MiB of requests at a time; this one can be made again when another has ended", r.maxBytes>>20))
			return
		case errors.As(err, &tooLarge):
			r.refuse(w, req, guestURL, http.StatusRequestEntityTooLarge, fmt.Sprintf("the model request is larger than %d MiB", gateway.MaxModelBody>>20))
			return
		case err != nil:
			r.refuse(w, req, guestURL, http.StatusBadRequest, "the model request could not be read: "+err.Error())
			return
		}
		checked, err := gateway.CheckModelBody(raw)
		if err != nil {
			r.refuse(w, req, guestURL, http.StatusBadRequest, err.Error())
			return
		}
		// The provider reads what was checked, whole, with its length.
		req.Body = io.NopCloser(bytes.NewReader(checked))
		req.ContentLength = int64(len(checked))
		req.TransferEncoding = nil
		req.Header.Del("Transfer-Encoding")
		req.Header.Set("Content-Length", fmt.Sprint(len(checked)))
	}
	r.m.report(true, true, "", req.Method, guestURL)
	r.proxy.ServeHTTP(w, req)
}

// refuse answers a model call the gateway refused, in the words a refusal
// of decide has, and records it.
func (r *relay) refuse(w http.ResponseWriter, req *http.Request, guestURL string, status int, reason string) {
	r.m.report(false, true, reason, req.Method, guestURL)
	r.fail(w, status, gateway.Refusal(r.m.policyMode(), reason))
}

func (r *relay) fail(w http.ResponseWriter, status int, text string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Connection", "close")
	w.WriteHeader(status)
	fmt.Fprintf(w, "%d %s: %s", status, http.StatusText(status), text)
}

// policyMode is the network mode in force, for the words of a refusal.
func (m *machine) policyMode() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.net.Mode
}
