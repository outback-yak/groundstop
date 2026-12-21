package daemon

// The network of a running sandbox behind the API: its policy and the record of its requests (SPEC 7, docs/API.md).

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/drivers"
	"github.com/outback-yak/groundstop/internal/event"
	"github.com/outback-yak/groundstop/internal/flock"
	"github.com/outback-yak/groundstop/internal/gateway"
	"github.com/outback-yak/groundstop/internal/sandboxfile"
	"github.com/outback-yak/groundstop/internal/store"
	"github.com/outback-yak/groundstop/internal/supervisor"
)

// Bounds of the network routes.
const (
	// maxHostsShown is the most hosts GET network lists.
	maxHostsShown = 100
	// maxHostsCounted is the most distinct hosts counted one by one; the
	// rest are counted together under otherHosts (SPEC 7.3).
	maxHostsCounted = 1000
	otherHosts      = "(other hosts)"
	// Pages of GET requests.
	defaultPage = 50
	maxPage     = 200
)

// registerNetwork adds the routes.
func (d *Daemon) registerNetwork() {
	d.sandboxRoutes["network"] = func(w http.ResponseWriter, r *http.Request, id string, rest []string) {
		if len(rest) != 0 {
			writeError(w, http.StatusNotFound, api.CodeNotFound, "no such route")
			return
		}
		switch r.Method {
		case http.MethodGet:
			d.handleGetNetwork(w, id)
		case http.MethodPost:
			d.handleSetNetwork(w, r, id)
		default:
			method(w, r, http.MethodGet, http.MethodPost)
		}
	}
	d.sandboxRoutes["requests"] = func(w http.ResponseWriter, r *http.Request, id string, rest []string) {
		if len(rest) != 0 {
			writeError(w, http.StatusNotFound, api.CodeNotFound, "no such route")
			return
		}
		if method(w, r, http.MethodGet) {
			d.handleRequests(w, r, id)
		}
	}
}

// handleGetNetwork answers the policy, the counts and the busiest hosts:
// GET /v1/sandboxes/{id}/network.
func (d *Daemon) handleGetNetwork(w http.ResponseWriter, id string) {
	sb, err := d.inspect(id, false)
	if err != nil {
		writeError(w, http.StatusNotFound, api.CodeNotFound, "no such sandbox")
		return
	}
	dir := d.layout.Sandbox(id)
	n := sb.Network
	if n == nil {
		n = netFromSpec(dir)
	}
	out := api.Network{
		Mode: n.Mode, Allow: n.Allow, Registries: n.Registries,
		Reached: n.Reached, Blocked: n.Blocked, ModelCalls: n.ModelCalls,
		Hosts: hostCounts(dir), RegistryHosts: gateway.RegistryHosts(),
	}
	if out.Allow == nil {
		out.Allow = []string{}
	}
	out.Rules = []sandboxfile.Rule{}
	if spec, err := store.ReadSpec(dir); err == nil {
		out.Rules = gateway.RulesOn(out.Allow, spec.Network.Allow)
	}
	writeJSON(w, http.StatusOK, out)
}

// netFromSpec is the policy of a sandbox that has never kept one: what its
// sandbox file says, as the supervisor starts it.
func netFromSpec(dir string) *store.NetStatus {
	n := &store.NetStatus{Mode: gateway.Sealed, Allow: []string{}}
	if spec, err := store.ReadSpec(dir); err == nil {
		if spec.Network.Mode != "" {
			n.Mode = spec.Network.Mode
		}
		n.Registries = spec.Network.Registries
		n.Allow = gateway.Hosts(spec.Network.Allow)
	}
	return n
}

// handleSetNetwork changes the policy: POST /v1/sandboxes/{id}/network. A
// running sandbox takes it at once, through its supervisor. A stopped one
// takes it in its kept state, which its next start uses.
func (d *Daemon) handleSetNetwork(w http.ResponseWriter, r *http.Request, id string) {
	var req api.NetworkRequest
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if !decodeBody(w, r, &req, false) {
		return
	}
	// Check the change before anything is asked of anyone.
	if _, err := supervisor.ChangeNet(store.NetStatus{}, req); err != nil {
		writeError(w, http.StatusBadRequest, api.CodeBadRequest, err.Error())
		return
	}
	dir := d.layout.Sandbox(id)
	// An agent on this computer has no network policy, running or not
	// (SPEC 14.1); nothing is kept for its next start either.
	if sb, err := d.inspect(id, false); err == nil && sb.Driver == drivers.Host {
		writeError(w, http.StatusConflict, api.CodeNotSandboxed,
			"this agent runs on this computer, not in a sandbox: Groundstop has no network policy to change for it")
		return
	}
	// A supervisor that is starting or stopping has neither its socket nor
	// its lock free for a moment; try again until one of them answers.
	deadline := time.Now().Add(5 * time.Second)
	for {
		sb, err := d.inspect(id, false)
		if err != nil {
			writeError(w, http.StatusNotFound, api.CodeNotFound, "no such sandbox")
			return
		}
		if sb.Supervisor != supervisorGone {
			_, err := supervisor.NewClient(dir, 6*time.Second).SetNetwork(req)
			var apiErr *api.Error
			switch {
			case err == nil:
				d.answerSandbox(w, id)
				return
			case errors.As(err, &apiErr):
				writeAPIError(w, apiErr)
				return
			case !errors.Is(err, supervisor.ErrNoSupervisor) && !errors.Is(err, supervisor.ErrStopping):
				writeError(w, http.StatusServiceUnavailable, api.CodeInternal, "the sandbox's supervisor did not take the change: "+err.Error())
				return
			}
		}
		done, err := d.changeKeptNet(dir, id, req)
		switch {
		case err != nil:
			writeError(w, http.StatusInternalServerError, api.CodeInternal, err.Error())
			return
		case done:
			d.answerSandbox(w, id)
			return
		case time.Now().After(deadline):
			writeError(w, http.StatusServiceUnavailable, api.CodeInternal, "the sandbox is starting or stopping; try again in a moment")
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (d *Daemon) answerSandbox(w http.ResponseWriter, id string) {
	sb, err := d.inspect(id, true)
	if err != nil {
		writeError(w, http.StatusNotFound, api.CodeNotFound, "no such sandbox")
		return
	}
	writeJSON(w, http.StatusOK, sb)
}

// changeKeptNet changes the kept policy of a sandbox that has no
// supervisor. It reports false when the sandbox's lock is held, by a
// supervisor that is starting or stopping. Holding the lock makes this
// process the event log's one writer for the moment.
func (d *Daemon) changeKeptNet(dir, id string, req api.NetworkRequest) (bool, error) {
	lock, err := flock.TryLock(filepath.Join(dir, store.LockFile))
	if errors.Is(err, flock.ErrLocked) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer lock.Close()
	st, err := store.ReadState(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	cur := st.Net
	if cur == nil {
		cur = netFromSpec(dir)
	}
	next, err := supervisor.ChangeNet(*cur, req)
	if err != nil {
		return false, err
	}
	if supervisor.SameNet(*cur, next) {
		return true, nil
	}
	log, err := event.Open(dir, id, event.Options{MaxBytes: d.opt.EventLogBytes})
	if err != nil {
		return false, err
	}
	_, err = log.Append(event.TypePolicyChanged, supervisor.PolicyEvent(next), nil)
	st.LastSeq = log.Seq()
	log.Close()
	if err != nil {
		return false, err
	}
	st.Net, st.Updated = &next, store.Now()
	return true, store.WriteState(dir, st)
}

// ---- the record ----

// netEvent is what is read of a net.decision event.
type netEvent struct {
	Seq  uint64 `json:"seq"`
	T    string `json:"t"`
	Type string `json:"type"`
	Data struct {
		Decision string `json:"decision"`
		Model    bool   `json:"model"`
		Reason   string `json:"reason"`
		Guest    struct {
			Method string `json:"method"`
			URL    string `json:"url"`
		} `json:"guest"`
	} `json:"data"`
}

// netMarker is in the line of every net.decision event, as the log writes
// it. Lines without it are not decoded.
var netMarker = []byte(`"type":"` + event.TypeNetDecision + `"`)

func decodeNet(line []byte) (netEvent, bool) {
	var ev netEvent
	if !bytes.Contains(line, netMarker) || json.Unmarshal(line, &ev) != nil || ev.Type != event.TypeNetDecision {
		return ev, false
	}
	return ev, true
}

// requestHost is the host a request named, as the record shows it: lower
// case, without a final dot, at most 253 bytes. It is the guest's word.
func requestHost(rawURL string) string {
	// The host is read from the part before the path, so that a path Go
	// cannot parse (a control character in it) still leaves the host.
	head := rawURL
	if i := strings.Index(head, "://"); i >= 0 {
		if j := strings.IndexAny(head[i+3:], "/?#"); j >= 0 {
			head = head[:i+3+j]
		}
	}
	u, err := url.Parse(head)
	if err != nil {
		return ""
	}
	h := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if len(h) > 253 {
		h = h[:253]
	}
	return strings.ToValidUTF8(h, "")
}

// hostCounts counts the requests of the log per host, busiest first. Model
// calls are counted in model_calls, not here.
func hostCounts(dir string) []api.HostCount {
	counts := map[string]*api.HostCount{}
	for _, name := range []string{event.PreviousFile, event.CurrentFile} {
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		r := bufio.NewReaderSize(f, 64<<10)
		for {
			line, err := r.ReadSlice('\n')
			if errors.Is(err, bufio.ErrBufferFull) {
				// A line longer than the buffer is not a net.decision event
				// (their guest values are bounded); skip the rest of it.
				for errors.Is(err, bufio.ErrBufferFull) {
					_, err = r.ReadSlice('\n')
				}
				continue
			}
			if ev, ok := decodeNet(line); ok && !ev.Data.Model {
				host := requestHost(ev.Data.Guest.URL)
				c := counts[host]
				if c == nil {
					if len(counts) >= maxHostsCounted {
						host = otherHosts
					}
					if c = counts[host]; c == nil {
						c = &api.HostCount{Host: host}
						counts[host] = c
					}
				}
				if ev.Data.Decision == "allow" {
					c.Reached++
				} else {
					c.Blocked++
				}
			}
			if err != nil {
				break
			}
		}
		f.Close()
	}
	out := make([]api.HostCount, 0, len(counts))
	for _, c := range counts {
		out = append(out, *c)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i].Reached+out[i].Blocked, out[j].Reached+out[j].Blocked
		if a != b {
			return a > b
		}
		return out[i].Host < out[j].Host
	})
	if len(out) > maxHostsShown {
		out = out[:maxHostsShown]
	}
	return out
}

// handleRequests answers one page of the network record, newest first:
// GET /v1/sandboxes/{id}/requests.
func (d *Daemon) handleRequests(w http.ResponseWriter, r *http.Request, id string) {
	q := r.URL.Query()
	outcome := q.Get("outcome")
	if outcome != "" && outcome != "allow" && outcome != "deny" {
		writeError(w, http.StatusBadRequest, api.CodeBadRequest, "outcome must be allow or deny")
		return
	}
	host := strings.TrimSuffix(strings.ToLower(q.Get("host")), ".")
	model := q.Get("model") == "true"
	var before uint64
	if v := q.Get("before"); v != "" {
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, api.CodeBadRequest, "before must be an event's sequence number")
			return
		}
		before = n
	}
	limit := defaultPage
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > maxPage {
			writeError(w, http.StatusBadRequest, api.CodeBadRequest, "limit must be a number from 1 to 200")
			return
		}
		limit = n
	}
	dir := d.layout.Sandbox(id)
	page := api.NetRequests{Requests: []api.NetRequest{}, Complete: firstSeq(dir) <= 1}
	last := uint64(0) // the seq of the event read before, to skip repeats after a rotation
	stop := errors.New("page full")
	err := eachEventBackward(dir, func(line []byte) error {
		ev, ok := decodeNet(line)
		if !ok || (last != 0 && ev.Seq >= last) || (before != 0 && ev.Seq >= before) {
			return nil
		}
		last = ev.Seq
		if (ev.Data.Model && !model) || (outcome != "" && ev.Data.Decision != outcome) {
			return nil
		}
		reqHost := requestHost(ev.Data.Guest.URL)
		if host != "" && reqHost != host {
			return nil
		}
		if len(page.Requests) == limit {
			next := page.Requests[limit-1].Seq
			page.NextBefore = &next
			return stop
		}
		page.Requests = append(page.Requests, api.NetRequest{
			Seq: ev.Seq, T: ev.T, Decision: ev.Data.Decision, Model: ev.Data.Model, Reason: ev.Data.Reason,
			Method: ev.Data.Guest.Method, URL: ev.Data.Guest.URL, Host: reqHost,
		})
		return nil
	})
	if err != nil && err != stop {
		writeError(w, http.StatusInternalServerError, api.CodeInternal, "read the event log: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, page)
}

// firstSeq is the sequence number of the oldest event the log still holds,
// or 0 when it holds none. Above 1, rotation has removed older ones.
func firstSeq(dir string) uint64 {
	for _, name := range []string{event.PreviousFile, event.CurrentFile} {
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		line, _ := bufio.NewReaderSize(f, 64<<10).ReadSlice('\n')
		f.Close()
		var head struct {
			Seq uint64 `json:"seq"`
		}
		if json.Unmarshal(line, &head) == nil && head.Seq > 0 {
			return head.Seq
		}
	}
	return 0
}

// eachEventBackward calls fn with each line of the log, newest first: the
// current segment, then the older one. Both are opened before either is
// read, so a rotation in between shows lines twice, never loses them.
func eachEventBackward(dir string, fn func(line []byte) error) error {
	var files []*os.File
	for _, name := range []string{event.CurrentFile, event.PreviousFile} {
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		defer f.Close()
		files = append(files, f)
	}
	for _, f := range files {
		if err := linesBackward(f, fn); err != nil {
			return err
		}
	}
	return nil
}

// linesBackward calls fn with each line of f, last first, reading the file
// from its end in chunks. A line longer than the log allows is skipped.
func linesBackward(f *os.File, fn func(line []byte) error) error {
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	pos := fi.Size()
	const chunk = 64 << 10
	var carry []byte // the start of a line whose beginning is in an earlier chunk
	for pos > 0 {
		n := int64(chunk)
		if n > pos {
			n = pos
		}
		pos -= n
		buf := make([]byte, n, n+int64(len(carry)))
		if _, err := f.ReadAt(buf, pos); err != nil && err != io.EOF {
			return err
		}
		data := append(buf, carry...)
		first := bytes.IndexByte(data, '\n')
		if first < 0 && pos > 0 {
			carry = data
			if len(carry) > 2*event.MaxLineBytes {
				carry = nil // not a line of the log; drop it
			}
			continue
		}
		head := data
		if first >= 0 {
			head = data[:first]
			rest := data[first+1:]
			for len(rest) > 0 {
				i := bytes.LastIndexByte(rest[:len(rest)-1], '\n')
				line := rest[i+1:]
				rest = rest[:i+1]
				if err := fn(bytes.TrimSuffix(line, []byte("\n"))); err != nil {
					return err
				}
			}
		}
		carry = append([]byte{}, head...)
	}
	if len(carry) > 0 {
		return fn(carry)
	}
	return nil
}
