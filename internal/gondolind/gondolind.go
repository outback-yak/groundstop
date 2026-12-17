// Package gondolind drives Gondolin's native host engine, gondolind, which
// runs one virtual machine and everything on the host side of it: the
// network stack and its policy, the file server, and the channel to the
// programs in the guest.
//
// This package is the controller end of gondolind's protocol (its
// native/DESIGN.md, "Controller ⇄ daemon protocol"): frames on the daemon's
// standard input and output, each a 32-bit big-endian length followed by one
// CBOR map {v: 1, t: type, id?: number, p: payload}. A request carries an id
// and is answered by "<type>_result" with the same id.
//
// gondolind is trusted host code, like this package. What it passes on from
// the guest (a command's output, a file's content) is not: it arrives here
// as bytes, and this package hands it on as bytes without reading it.
package gondolind

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/outback-yak/groundstop/internal/cbor"
)

// maxFrame is the largest frame either side sends (4 MiB), with room for
// the envelope around a full payload.
const maxFrame = 4<<20 + 64<<10

// Message is one frame, taken apart.
type Message struct {
	Type string
	// ID is the request this message belongs to, or 0.
	ID uint64
	P  map[string]any
}

// Error is a request the daemon refused.
type Error struct {
	Request string
	Code    string
	Message string
}

func (e *Error) Error() string {
	return fmt.Sprintf("gondolind refused %s: %s (%s)", e.Request, e.Message, e.Code)
}

// Hello is the daemon's first frame.
type Hello struct {
	Protocol int64
	Version  string
	Features []string
	PID      int64
}

// Daemon is one running gondolind, and so one virtual machine.
type Daemon struct {
	Hello Hello

	cmd   *exec.Cmd
	stdin io.WriteCloser

	wmu sync.Mutex // one frame at a time

	mu      sync.Mutex
	nextID  uint64
	pending map[uint64]chan Message // requests waiting for their result
	streams map[uint64]chan Message // file operations, by request id
	procs   map[uint32]*Process     // commands in the guest, by exec id
	nextEx  uint32
	onEvent func(Message)

	handlers map[string]Handler  // the daemon's own requests, by type
	bodies   map[uint64]*offered // request bodies offered to the daemon
	nextBody uint64

	done chan struct{} // closed when the daemon's output ends
	err  error         // why, once done is closed
}

// Start runs the gondolind binary at path and waits for its greeting.
// stderr receives the daemon's own diagnostics. onEvent, if not nil, is
// called for what the daemon reports unasked: status, log, exit and error.
// It runs on the reading goroutine and must not block.
func Start(ctx context.Context, path string, args []string, stderr io.Writer, onEvent func(Message)) (*Daemon, error) {
	cmd := exec.Command(path, args...)
	cmd.Stderr = stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start gondolind: %w", err)
	}
	d := &Daemon{
		cmd: cmd, stdin: stdin, nextEx: 1, onEvent: onEvent,
		pending: map[uint64]chan Message{}, streams: map[uint64]chan Message{}, procs: map[uint32]*Process{},
		handlers: map[string]Handler{}, bodies: map[uint64]*offered{},
		done: make(chan struct{}),
	}
	d.handlers["body_pull"] = d.serveBody
	hello := make(chan Message, 1)
	go d.read(bufio.NewReaderSize(stdout, 256<<10), hello)

	select {
	case m := <-hello:
		d.Hello = Hello{Version: text(m.P, "version"), Protocol: integer(m.P, "protocol"), PID: integer(m.P, "pid")}
		if list, ok := m.P["features"].([]any); ok {
			for _, f := range list {
				if s, ok := f.(string); ok {
					d.Hello.Features = append(d.Hello.Features, s)
				}
			}
		}
		if d.Hello.Protocol != 1 {
			d.Kill()
			return nil, fmt.Errorf("gondolind speaks protocol %d; this version of Groundstop speaks 1", d.Hello.Protocol)
		}
		return d, nil
	case <-d.done:
		return nil, fmt.Errorf("gondolind ended before it said hello: %w", d.Err())
	case <-ctx.Done():
		d.Kill()
		return nil, ctx.Err()
	case <-time.After(10 * time.Second):
		d.Kill()
		return nil, errors.New("gondolind did not say hello within 10 seconds")
	}
}

// Done is closed when the daemon has ended. The machine ends with it.
func (d *Daemon) Done() <-chan struct{} { return d.done }

// Err says why the daemon ended, once Done is closed.
func (d *Daemon) Err() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.err
}

// Kill ends the daemon at once. The daemon takes its machine with it.
func (d *Daemon) Kill() {
	_ = d.cmd.Process.Kill()
}

// Shutdown asks the daemon to stop the machine and exit, and waits for it.
// Closing the daemon's input has the same effect, which is what happens if
// this process dies.
func (d *Daemon) Shutdown(ctx context.Context) error {
	_, err := d.Call(ctx, "shutdown", nil)
	d.stdin.Close()
	select {
	case <-d.done:
	case <-ctx.Done():
		d.Kill()
		<-d.done
	}
	return err
}

// read takes frames off the daemon's output until it ends.
func (d *Daemon) read(r *bufio.Reader, hello chan<- Message) {
	var err error
	for first := true; ; first = false {
		var m Message
		if m, err = readFrame(r); err != nil {
			break
		}
		if first {
			if m.Type != "hello" {
				err = fmt.Errorf("the first frame is %q, not hello", m.Type)
				break
			}
			hello <- m
			continue
		}
		d.dispatch(m)
	}
	waitErr := d.cmd.Wait()
	if errors.Is(err, io.EOF) {
		err = waitErr
		if err == nil {
			err = errors.New("gondolind exited")
		}
	}
	d.mu.Lock()
	d.err = err
	pending, streams, procs := d.pending, d.streams, d.procs
	d.pending, d.streams, d.procs = map[uint64]chan Message{}, map[uint64]chan Message{}, map[uint32]*Process{}
	d.mu.Unlock()
	close(d.done)
	// Whoever waits learns that there is nothing left to wait for.
	for _, ch := range pending {
		close(ch)
	}
	for _, ch := range streams {
		close(ch)
	}
	for _, p := range procs {
		p.finish(-1, err)
	}
}

func readFrame(r *bufio.Reader) (Message, error) {
	var head [4]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return Message{}, err
	}
	size := binary.BigEndian.Uint32(head[:])
	if size > maxFrame {
		return Message{}, fmt.Errorf("a frame of %d bytes is larger than the protocol allows", size)
	}
	body := make([]byte, size)
	if _, err := io.ReadFull(r, body); err != nil {
		return Message{}, err
	}
	v, err := cbor.Unmarshal(body)
	if err != nil {
		return Message{}, err
	}
	env, ok := v.(map[string]any)
	if !ok {
		return Message{}, errors.New("a frame that is not a map")
	}
	m := Message{Type: text(env, "t"), ID: uint64(integer(env, "id"))}
	m.P, _ = env["p"].(map[string]any)
	if m.P == nil {
		m.P = map[string]any{}
	}
	return m, nil
}

func (d *Daemon) dispatch(m Message) {
	switch m.Type {
	case "exec_output", "exec_response", "client_stdin_ack", "client_error":
		id, ok := m.P["id"].(int64)
		d.mu.Lock()
		p := d.procs[uint32(id)]
		if ok && m.Type == "exec_response" || (m.Type == "client_error" && p != nil) {
			delete(d.procs, uint32(id))
		}
		d.mu.Unlock()
		if p == nil {
			if m.Type == "client_error" && d.onEvent != nil {
				d.onEvent(m)
			}
			return
		}
		switch m.Type {
		case "exec_output":
			data, _ := m.P["data"].([]byte)
			if text(m.P, "stream") == "stderr" {
				p.stderr.add(data)
			} else {
				p.stdout.add(data)
			}
		case "client_stdin_ack":
			p.acked(integer(m.P, "bytes"))
		case "exec_response":
			p.finish(int(integer(m.P, "exit_code")), nil)
		case "client_error":
			p.finish(-1, &Error{Request: "exec", Code: text(m.P, "code"), Message: text(m.P, "message")})
		}
		return
	case "file_started", "file_read_data":
		d.mu.Lock()
		ch := d.streams[m.ID]
		d.mu.Unlock()
		if ch != nil {
			ch <- m
		}
		return
	}
	if strings.HasSuffix(m.Type, "_result") && m.ID != 0 {
		d.mu.Lock()
		ch := d.pending[m.ID]
		delete(d.pending, m.ID)
		stream := d.streams[m.ID]
		delete(d.streams, m.ID)
		d.mu.Unlock()
		if stream != nil {
			close(stream)
		}
		if ch != nil {
			ch <- m
		}
		return
	}
	if m.Type == "body_release" {
		d.mu.Lock()
		delete(d.bodies, uint64(integer(m.P, "stream")))
		d.mu.Unlock()
		return
	}
	// A request of the daemon's own: answered off this goroutine, since an
	// answer may need requests of ours, whose results arrive here.
	if m.ID != 0 {
		d.mu.Lock()
		handler := d.handlers[m.Type]
		d.mu.Unlock()
		go func() {
			result := map[string]any{"ok": false, "code": "unsupported", "message": "this controller does not answer " + m.Type}
			if handler != nil {
				out, err := handler(m.P)
				if err != nil {
					result = map[string]any{"ok": false, "code": "failed", "message": err.Error()}
				} else {
					if out == nil {
						out = map[string]any{}
					}
					out["ok"] = true
					result = out
				}
			}
			_ = d.send(m.Type+"_result", m.ID, result)
		}()
		return
	}
	if d.onEvent != nil {
		d.onEvent(m)
	}
}

// Handler answers one kind of request the daemon makes of its controller,
// such as the decision about a guest's network request. What it returns is
// the result's payload.
type Handler func(p map[string]any) (map[string]any, error)

// Handle sets the handler for one type of request. Set it before the
// session is configured to ask for such requests.
func (d *Daemon) Handle(typ string, h Handler) {
	d.mu.Lock()
	d.handlers[typ] = h
	d.mu.Unlock()
}

// pullChunk is how much of a body moves in one message.
const pullChunk = 1 << 20

// ReadBody returns the whole body of a request or response head the daemon
// showed in a hook call, or an error if it is larger than limit. A head
// carries the beginning of its body; the rest is asked for.
func (d *Daemon) ReadBody(ctx context.Context, head map[string]any, limit int) ([]byte, error) {
	prefix, _ := head["body_prefix"].([]byte)
	if complete, _ := head["body_complete"].(bool); complete {
		return prefix, nil
	}
	if _, has := head["body"]; !has {
		return prefix, nil
	}
	stream := uint64(integer(head, "body"))
	var body []byte
	for {
		p, err := d.Call(ctx, "body_pull", map[string]any{"stream": stream, "max": pullChunk, "offset": len(body)})
		if err != nil {
			return nil, err
		}
		data, _ := p["data"].([]byte)
		if len(body)+len(data) > limit {
			return nil, fmt.Errorf("the body is larger than %d bytes", limit)
		}
		body = append(body, data...)
		if eof, _ := p["eof"].(bool); eof || len(data) == 0 {
			return body, nil
		}
	}
}

// maxInlineBody is the largest body that travels inside a decision. A
// message of the controller protocol is at most 4 MiB; the rest of the
// decision is far smaller than the room left.
const maxInlineBody = 3<<20 + 512<<10

// Body describes a body for a hook decision. One that fits travels in the
// decision; a larger one is offered as a stream the daemon reads in pieces.
//
// The difference reaches the server the request goes to: gondolind sends a
// body it was given whole with its length, and a stream, whose length it is
// not told, in chunks. Some servers (Splash among them) refuse a chunked
// request, so every body that can travel whole does.
func (d *Daemon) Body(data []byte) map[string]any {
	if len(data) <= maxInlineBody {
		return map[string]any{"kind": "bytes", "data": data}
	}
	d.mu.Lock()
	d.nextBody++
	id := d.nextBody
	d.bodies[id] = &offered{data: data}
	d.mu.Unlock()
	return map[string]any{"kind": "stream", "stream": id}
}

// offered is a body the daemon reads in pieces, and how far it has read.
type offered struct {
	data []byte
	next int64
}

// serveBody answers the daemon's request for a piece of an offered body.
// The daemon either names the position it reads from or, by naming none,
// carries on after the piece it had last.
func (d *Daemon) serveBody(p map[string]any) (map[string]any, error) {
	stream := uint64(integer(p, "stream"))
	d.mu.Lock()
	defer d.mu.Unlock()
	body, ok := d.bodies[stream]
	if !ok {
		return nil, errors.New("no such body")
	}
	data := body.data
	offset := body.next
	if _, named := p["offset"]; named && p["offset"] != nil {
		offset = integer(p, "offset")
	}
	if offset < 0 || offset > int64(len(data)) {
		return nil, errors.New("offset outside the body")
	}
	max := integer(p, "max")
	if max <= 0 || max > pullChunk {
		max = pullChunk
	}
	end := min(offset+max, int64(len(data)))
	body.next = end
	eof := end == int64(len(data))
	if eof {
		delete(d.bodies, stream)
	}
	return map[string]any{"stream": stream, "data": data[offset:end], "eof": eof}, nil
}

// send writes one frame.
func (d *Daemon) send(typ string, id uint64, p map[string]any) error {
	if p == nil {
		p = map[string]any{}
	}
	// The id is always there: 0 says that no answer is expected.
	env := map[string]any{"v": 1, "t": typ, "id": id, "p": p}
	body, err := cbor.Marshal(env)
	if err != nil {
		return err
	}
	if len(body) > maxFrame {
		return fmt.Errorf("a %s message of %d bytes is larger than the protocol allows", typ, len(body))
	}
	frame := binary.BigEndian.AppendUint32(make([]byte, 0, 4+len(body)), uint32(len(body)))
	frame = append(frame, body...)
	d.wmu.Lock()
	defer d.wmu.Unlock()
	if _, err := d.stdin.Write(frame); err != nil {
		return fmt.Errorf("gondolind is gone: %w", err)
	}
	return nil
}

// Notify sends a message that has no answer.
func (d *Daemon) Notify(typ string, p map[string]any) error { return d.send(typ, 0, p) }

// Call sends a request and waits for its result. A result that says
// ok: false is returned as an *Error.
func (d *Daemon) Call(ctx context.Context, typ string, p map[string]any) (map[string]any, error) {
	id, ch := d.request()
	if err := d.send(typ, id, p); err != nil {
		d.forget(id)
		return nil, err
	}
	return d.await(ctx, typ, id, ch)
}

func (d *Daemon) request() (uint64, chan Message) {
	ch := make(chan Message, 1)
	d.mu.Lock()
	d.nextID++
	id := d.nextID
	d.pending[id] = ch
	d.mu.Unlock()
	return id, ch
}

func (d *Daemon) forget(id uint64) {
	d.mu.Lock()
	delete(d.pending, id)
	delete(d.streams, id)
	d.mu.Unlock()
}

func (d *Daemon) await(ctx context.Context, typ string, id uint64, ch chan Message) (map[string]any, error) {
	select {
	case m, ok := <-ch:
		if !ok {
			return nil, fmt.Errorf("gondolind ended during %s: %w", typ, d.Err())
		}
		if ok, _ := m.P["ok"].(bool); !ok {
			return nil, &Error{Request: typ, Code: text(m.P, "code"), Message: text(m.P, "message")}
		}
		return m.P, nil
	case <-ctx.Done():
		d.forget(id)
		return nil, ctx.Err()
	}
}

// ---- files in the guest ----

// WriteFile writes a file in the guest from r.
func (d *Daemon) WriteFile(ctx context.Context, path string, r io.Reader) error {
	id, ch := d.request()
	started := make(chan Message, 1)
	d.mu.Lock()
	d.streams[id] = started
	d.mu.Unlock()
	if err := d.send("file_write", id, map[string]any{"path": path}); err != nil {
		d.forget(id)
		return err
	}
	// The guest says when it is ready for the content; a refusal arrives as
	// the result instead.
	select {
	case _, ok := <-started:
		if !ok {
			_, err := d.await(ctx, "file_write", id, ch)
			if err == nil {
				err = errors.New("gondolind closed the upload before it began")
			}
			return err
		}
	case <-ctx.Done():
		d.forget(id)
		return ctx.Err()
	}
	buf := make([]byte, 256<<10)
	for {
		n, err := io.ReadFull(r, buf)
		eof := err == io.EOF || err == io.ErrUnexpectedEOF
		if err != nil && !eof {
			_ = d.send("file_cancel", id, map[string]any{"message": err.Error()})
			d.forget(id)
			return err
		}
		chunk := map[string]any{"data": append([]byte(nil), buf[:n]...)}
		if eof {
			chunk["eof"] = true
		}
		if err := d.send("file_write_data", id, chunk); err != nil {
			d.forget(id)
			return err
		}
		if eof {
			break
		}
	}
	_, err := d.await(ctx, "file_write", id, ch)
	return err
}

// ---- commands in the guest ----

// client is the one sandbox connection this controller opens.
const client = 1

// Open announces this controller's connection and boots the machine. It
// returns once a first command has run in the guest, which is how readiness
// is known.
//
// mount and binds are where the guest finds the folders the daemon serves
// (configure.vfs); both are empty when it serves none.
func (d *Daemon) Open(ctx context.Context, mount string, binds []string) error {
	if err := d.Notify("client_open", map[string]any{"client": client}); err != nil {
		return err
	}
	boot := map[string]any{"client": client}
	if mount != "" {
		boot["fuseMount"], boot["fuseBinds"] = mount, binds
	}
	if err := d.Notify("boot", boot); err != nil {
		return err
	}
	p, err := d.Exec(ExecOptions{Cmd: "/bin/true"})
	if err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() {
		code, err := p.Wait()
		if err == nil && code != 0 {
			err = fmt.Errorf("the first command in the guest exited with status %d", code)
		}
		done <- err
	}()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return fmt.Errorf("the guest did not come up: %w", ctx.Err())
	}
}

// ExecOptions describe a command to run in the guest.
type ExecOptions struct {
	Cmd  string
	Argv []string
	// Env is KEY=VALUE pairs. The host's environment is never passed on.
	Env   []string
	Cwd   string
	Stdin bool
}

// Exec starts a command in the guest.
func (d *Daemon) Exec(opt ExecOptions) (*Process, error) {
	d.mu.Lock()
	id := d.nextEx
	d.nextEx++
	p := &Process{d: d, id: id, exited: make(chan struct{})}
	p.stdout = newStream(func(n int) { p.grant("stdout", n) })
	p.stderr = newStream(func(n int) { p.grant("stderr", n) })
	p.ackCond = sync.NewCond(&p.mu)
	d.procs[id] = p
	d.mu.Unlock()

	msg := map[string]any{"client": client, "id": id, "cmd": opt.Cmd}
	if len(opt.Argv) > 0 {
		msg["argv"] = opt.Argv
	}
	if len(opt.Env) > 0 {
		msg["env"] = opt.Env
	}
	if opt.Cwd != "" {
		msg["cwd"] = opt.Cwd
	}
	if opt.Stdin {
		msg["stdin"] = true
	}
	if err := d.Notify("exec", msg); err != nil {
		d.mu.Lock()
		delete(d.procs, id)
		d.mu.Unlock()
		return nil, err
	}
	return p, nil
}

// Run runs a command to its end and returns what it printed. It is for
// short commands whose output is small.
func (d *Daemon) Run(ctx context.Context, opt ExecOptions, stdin []byte) (stdout string, code int, err error) {
	opt.Stdin = stdin != nil
	p, err := d.Exec(opt)
	if err != nil {
		return "", -1, err
	}
	if stdin != nil {
		go func() {
			_, _ = p.Write(stdin)
			_ = p.CloseStdin()
		}()
	}
	var out, errOut strings.Builder
	copied := make(chan struct{}, 2)
	go func() {
		_, _ = io.Copy(&out, io.LimitReader(p.Stdout(), 1<<20))
		_, _ = io.Copy(io.Discard, p.Stdout())
		copied <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(&errOut, io.LimitReader(p.Stderr(), 64<<10))
		_, _ = io.Copy(io.Discard, p.Stderr())
		copied <- struct{}{}
	}()
	done := make(chan struct{})
	go func() { code, err = p.Wait(); <-copied; <-copied; close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
		return "", -1, ctx.Err()
	}
	if err == nil && code != 0 {
		err = fmt.Errorf("%s exited with status %d: %s", opt.Cmd, code, strings.TrimSpace(errOut.String()))
	}
	return out.String(), code, err
}

// Process is a command running in the guest. Everything it prints was
// written by the guest.
type Process struct {
	d      *Daemon
	id     uint32
	stdout *stream
	stderr *stream

	mu      sync.Mutex
	ackCond *sync.Cond
	unacked int64 // bytes of input sent and not yet passed to the guest
	code    int
	err     error
	exited  chan struct{}
	once    sync.Once
}

// Stdout and Stderr are the command's output. Reading is what lets the
// guest print more: output the reader has not taken is not asked for.
func (p *Process) Stdout() io.Reader { return p.stdout }
func (p *Process) Stderr() io.Reader { return p.stderr }

// grant tells the guest it may print as much again as was just read.
func (p *Process) grant(which string, n int) {
	select {
	case <-p.exited:
		return
	default:
	}
	_ = p.d.Notify("exec_window", map[string]any{"client": client, "id": p.id, which: n})
}

const (
	stdinChunk  = 32 << 10 // below the daemon's limit for one stdin message
	stdinWindow = 1 << 20  // input sent ahead of what the guest has taken
)

// Write sends input to the command. It waits while the guest is not
// reading, so a slow guest holds the writer and not memory.
func (p *Process) Write(b []byte) (int, error) {
	written := 0
	for len(b) > 0 {
		chunk := b
		if len(chunk) > stdinChunk {
			chunk = chunk[:stdinChunk]
		}
		p.mu.Lock()
		for p.unacked > stdinWindow && !p.isExited() {
			p.ackCond.Wait()
		}
		p.unacked += int64(len(chunk))
		p.mu.Unlock()
		if p.isExited() {
			return written, io.ErrClosedPipe
		}
		if err := p.d.Notify("stdin", map[string]any{"client": client, "id": p.id, "data": append([]byte(nil), chunk...)}); err != nil {
			return written, err
		}
		written += len(chunk)
		b = b[len(chunk):]
	}
	return written, nil
}

// CloseStdin tells the command that its input has ended.
func (p *Process) CloseStdin() error {
	return p.d.Notify("stdin", map[string]any{"client": client, "id": p.id, "eof": true})
}

// Signal sends a signal to the command's process group.
func (p *Process) Signal(sig int) error {
	return p.d.Notify("exec_signal", map[string]any{"client": client, "id": p.id, "signal": sig})
}

func (p *Process) acked(n int64) {
	p.mu.Lock()
	p.unacked -= n
	p.mu.Unlock()
	p.ackCond.Broadcast()
}

func (p *Process) isExited() bool {
	select {
	case <-p.exited:
		return true
	default:
		return false
	}
}

func (p *Process) finish(code int, err error) {
	p.once.Do(func() {
		p.mu.Lock()
		p.code, p.err = code, err
		p.mu.Unlock()
		close(p.exited)
		p.stdout.close()
		p.stderr.close()
		p.ackCond.Broadcast()
	})
}

// Wait returns the command's exit status once it has ended.
func (p *Process) Wait() (int, error) {
	<-p.exited
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.code, p.err
}

// stream is one of a command's outputs: what arrived and was not read yet.
// The guest prints against credit, and reading returns the credit, so the
// buffer never holds more than the guest's window.
type stream struct {
	mu     sync.Mutex
	cond   *sync.Cond
	buf    []byte
	closed bool
	grant  func(n int)
}

func newStream(grant func(int)) *stream {
	s := &stream{grant: grant}
	s.cond = sync.NewCond(&s.mu)
	return s
}

func (s *stream) add(data []byte) {
	s.mu.Lock()
	s.buf = append(s.buf, data...)
	s.mu.Unlock()
	s.cond.Signal()
}

func (s *stream) close() {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.cond.Broadcast()
}

func (s *stream) Read(p []byte) (int, error) {
	s.mu.Lock()
	for len(s.buf) == 0 && !s.closed {
		s.cond.Wait()
	}
	if len(s.buf) == 0 {
		s.mu.Unlock()
		return 0, io.EOF
	}
	n := copy(p, s.buf)
	s.buf = s.buf[n:]
	if len(s.buf) == 0 {
		s.buf = nil
	}
	s.mu.Unlock()
	s.grant(n)
	return n, nil
}

// ---- reading payloads ----

func text(p map[string]any, key string) string {
	s, _ := p[key].(string)
	return s
}

func integer(p map[string]any, key string) int64 {
	switch n := p[key].(type) {
	case int64:
		return n
	case uint64:
		return int64(n)
	}
	return 0
}

// DefaultPath is where gondolind is looked for when host configuration does
// not say: beside the groundstop binary.
func DefaultPath() string {
	exe, err := os.Executable()
	if err != nil {
		return "gondolind"
	}
	return exe[:strings.LastIndex(exe, "/")+1] + "gondolind"
}
