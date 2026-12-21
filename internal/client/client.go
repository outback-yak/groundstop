// Package client calls the Groundstop API over the daemon's Unix socket.
package client

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/provider"
	"github.com/outback-yak/groundstop/internal/version"
)

// ErrNotRunning means nothing answers on the daemon's socket.
var ErrNotRunning = errors.New("the Groundstop daemon is not running")

// Client calls one daemon.
type Client struct {
	http *http.Client
}

// New returns a client for the daemon listening on the socket at path.
func New(socket string) *Client {
	return &Client{http: &http.Client{Transport: Transport(socket)}}
}

// Transport carries HTTP requests to the daemon's socket, whatever host
// their address names. The web app forwards the page's calls with it.
func Transport(socket string) *http.Transport {
	return &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socket)
		},
	}
}

// Host is a placeholder host name: the socket decides where a request goes.
const Host = "groundstop"

const base = "http://" + Host

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return classify(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return readError(resp)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func classify(err error) error {
	var op *net.OpError
	if errors.As(err, &op) && op.Op == "dial" {
		return ErrNotRunning
	}
	return err
}

func readError(resp *http.Response) error {
	var body api.ErrorBody
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err := json.Unmarshal(b, &body); err != nil || body.Error == nil {
		return &api.Error{Status: resp.StatusCode, Code: api.CodeInternal, Message: "unexpected answer from the daemon: " + resp.Status}
	}
	body.Error.Status = resp.StatusCode
	return body.Error
}

// Version asks the daemon for its versions.
func (c *Client) Version(ctx context.Context) (api.Version, error) {
	var v api.Version
	return v, c.do(ctx, http.MethodGet, "/version", nil, &v)
}

// Create starts a sandbox.
func (c *Client) Create(ctx context.Context, req api.CreateRequest) (api.Sandbox, error) {
	var sb api.Sandbox
	return sb, c.do(ctx, http.MethodPost, "/"+version.API+"/sandboxes", req, &sb)
}

// List returns every sandbox.
func (c *Client) List(ctx context.Context) ([]api.Sandbox, error) {
	var l api.SandboxList
	err := c.do(ctx, http.MethodGet, "/"+version.API+"/sandboxes", nil, &l)
	return l.Sandboxes, err
}

// ListProject returns the sandboxes of one project, most recently active
// first. path is a folder or a sandbox file, in any spelling.
func (c *Client) ListProject(ctx context.Context, path string) ([]api.Sandbox, error) {
	var l api.SandboxList
	err := c.do(ctx, http.MethodGet, "/"+version.API+"/sandboxes?project="+url.QueryEscape(path), nil, &l)
	return l.Sandboxes, err
}

// Get returns one sandbox in detail.
func (c *Client) Get(ctx context.Context, id string) (api.Sandbox, error) {
	var sb api.Sandbox
	return sb, c.do(ctx, http.MethodGet, sandboxPath(id), nil, &sb)
}

// Stop stops a sandbox and returns its state afterwards.
func (c *Client) Stop(ctx context.Context, id string) (api.Sandbox, error) {
	var sb api.Sandbox
	return sb, c.do(ctx, http.MethodPost, sandboxPath(id)+"/stop", nil, &sb)
}

// Start starts a stopped or failed sandbox again and returns its state
// afterwards.
func (c *Client) Start(ctx context.Context, id string) (api.Sandbox, error) {
	return c.StartWith(ctx, id, api.StartRequest{})
}

// StartWith starts a stopped sandbox with the user's confirmation that its
// agent runs on this computer itself, when it does (SPEC 14.1).
func (c *Client) StartWith(ctx context.Context, id string, req api.StartRequest) (api.Sandbox, error) {
	var sb api.Sandbox
	var body any
	if req != (api.StartRequest{}) {
		body = req
	}
	return sb, c.do(ctx, http.MethodPost, sandboxPath(id)+"/start", body, &sb)
}

// Send hands the agent of a sandbox one message.
func (c *Client) Send(ctx context.Context, id, text string) (api.Sandbox, error) {
	var sb api.Sandbox
	return sb, c.do(ctx, http.MethodPost, sandboxPath(id)+"/messages", api.MessageRequest{Text: text}, &sb)
}

// Signin asks for a sign-in address for the web app. The daemon starts
// the web app if it is not running.
func (c *Client) Signin(ctx context.Context, req api.SigninRequest) (api.Signin, error) {
	var s api.Signin
	return s, c.do(ctx, http.MethodPost, "/"+version.API+"/web/signin", req, &s)
}

// Redeem spends a sign-in code. Only the web app calls it.
func (c *Client) Redeem(ctx context.Context, code string) (api.Redeemed, error) {
	var r api.Redeemed
	return r, c.do(ctx, http.MethodPost, "/"+version.API+"/web/redeem", api.RedeemRequest{Code: code}, &r)
}

// Providers lists the model providers and the state of each one's server.
func (c *Client) Providers(ctx context.Context) ([]api.Provider, error) {
	var l api.ProviderList
	err := c.do(ctx, http.MethodGet, "/"+version.API+"/providers", nil, &l)
	return l.Providers, err
}

// Provider returns one provider in detail.
func (c *Client) Provider(ctx context.Context, name string) (api.Provider, error) {
	var p api.Provider
	return p, c.do(ctx, http.MethodGet, providerPath(name), nil, &p)
}

// AddProvider adds a provider to the host's configuration.
func (c *Client) AddProvider(ctx context.Context, p provider.Provider) (api.Provider, error) {
	var out api.Provider
	return out, c.do(ctx, http.MethodPost, "/"+version.API+"/providers", p, &out)
}

// RemoveProvider removes a provider from the host's configuration.
func (c *Client) RemoveProvider(ctx context.Context, name string) error {
	return c.do(ctx, http.MethodDelete, providerPath(name), nil, nil)
}

// StartProvider starts a local provider's model server. It does not wait
// for the server to be ready. With switchOver, the model server of another provider at the same
// address is stopped first; without it, such a server is an error
// (address_in_use).
func (c *Client) StartProvider(ctx context.Context, name string, switchOver bool) (api.Provider, error) {
	var p api.Provider
	path := providerPath(name) + "/start"
	if switchOver {
		path += "?switch=true"
	}
	return p, c.do(ctx, http.MethodPost, path, nil, &p)
}

// ProviderLog reads the output of a provider's model server: from the byte
// offset after, or the last max bytes when after is negative.
func (c *Client) ProviderLog(ctx context.Context, name string, after, max int64) (api.ProviderLog, error) {
	var out api.ProviderLog
	q := url.Values{"max": {strconv.FormatInt(max, 10)}}
	if after >= 0 {
		q.Set("after", strconv.FormatInt(after, 10))
	}
	return out, c.do(ctx, http.MethodGet, providerPath(name)+"/log?"+q.Encode(), nil, &out)
}

// StopProvider stops a model server Groundstop started.
func (c *Client) StopProvider(ctx context.Context, name string) (api.Provider, error) {
	var p api.Provider
	return p, c.do(ctx, http.MethodPost, providerPath(name)+"/stop", nil, &p)
}

func providerPath(name string) string {
	return "/" + version.API + "/providers/" + url.PathEscape(name)
}

// Remove deletes a stopped sandbox.
func (c *Client) Remove(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, sandboxPath(id), nil, nil)
}

func sandboxPath(id string) string {
	return "/" + version.API + "/sandboxes/" + url.PathEscape(id)
}

// Event is one event from a stream.
type Event struct {
	Seq  uint64
	Type string
	// Raw is the event as one JSON object.
	Raw []byte
}

// Events streams a sandbox's events with a sequence number above after.
// With follow false it returns nil at the end of the log; with follow true
// it returns when ctx is done or the stream breaks.
func (c *Client) Events(ctx context.Context, id string, after uint64, follow bool, fn func(Event) error) error {
	path := sandboxPath(id) + "/events?after=" + strconv.FormatUint(after, 10) + "&follow=" + strconv.FormatBool(follow)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	resp, err := c.http.Do(req)
	if err != nil {
		return classify(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return readError(resp)
	}
	// Read the stream message by message. The daemon is trusted, but a line
	// is still bounded.
	br := bufio.NewReaderSize(resp.Body, 1<<20)
	var ev Event
	for {
		line, err := br.ReadSlice('\n')
		if err == bufio.ErrBufferFull {
			return errors.New("event stream: a line is too long")
		}
		if err != nil {
			if ctx.Err() != nil || err == io.EOF {
				return nil
			}
			return err
		}
		text := strings.TrimRight(string(line), "\r\n")
		switch {
		case text == "": // end of one message
			if ev.Raw != nil {
				if err := fn(ev); err != nil {
					return err
				}
			}
			ev = Event{}
		case strings.HasPrefix(text, ":"): // a keep-alive comment
		case strings.HasPrefix(text, "id: "):
			ev.Seq, _ = strconv.ParseUint(text[4:], 10, 64)
		case strings.HasPrefix(text, "event: "):
			ev.Type = text[7:]
		case strings.HasPrefix(text, "data: "):
			ev.Raw = []byte(text[6:])
		}
	}
}

// Describe returns a short text for an error from this package, suitable
// for a person.
func Describe(err error) string {
	var apiErr *api.Error
	if errors.As(err, &apiErr) {
		return apiErr.Message
	}
	return fmt.Sprint(err)
}
