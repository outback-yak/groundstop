package gondolind

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

// These tests boot a real virtual machine, so they run only where one can:
// GROUNDSTOP_TEST_GONDOLIND names the gondolind binary,
// GROUNDSTOP_TEST_KRUN_RUNNER the libkrun runner, and GROUNDSTOP_TEST_IMAGE a
// guest image gondolind can resolve (a name:tag or a build id).
func boot(t *testing.T) *Daemon {
	t.Helper()
	path, runner, image := os.Getenv("GROUNDSTOP_TEST_GONDOLIND"), os.Getenv("GROUNDSTOP_TEST_KRUN_RUNNER"), os.Getenv("GROUNDSTOP_TEST_IMAGE")
	if path == "" || runner == "" || image == "" {
		t.Skip("no gondolind to test against (see the comment above)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)
	var events []string
	d, err := Start(ctx, path, nil, os.Stderr, func(m Message) { events = append(events, fmt.Sprintf("%s %v", m.Type, m.P)) })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		d.Kill()
		<-d.Done()
	})
	if d.Hello.Version == "" || d.Hello.PID == 0 {
		t.Fatalf("hello: %+v", d.Hello)
	}
	if _, err := d.Call(ctx, "configure", map[string]any{
		"vm": map[string]any{
			"vmm": "krun", "krun_runner_path": runner, "image": image, "memory": "1G", "cpus": 2,
			"root_disk": map[string]any{"mode": "cow"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Call(ctx, "start", nil); err != nil {
		t.Fatal(err)
	}
	if err := d.Open(ctx, "", nil); err != nil {
		t.Fatalf("%v (events: %v)", err, events)
	}
	return d
}

func TestExecAndFiles(t *testing.T) {
	d := boot(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	out, code, err := d.Run(ctx, ExecOptions{Cmd: "/bin/sh", Argv: []string{"-c", "echo hello from $(uname -s); echo $GREETING; pwd"}, Env: []string{"GREETING=hi"}, Cwd: "/tmp"}, nil)
	if err != nil || code != 0 || out != "hello from Linux\nhi\n/tmp\n" {
		t.Fatalf("exec: %q, %d, %v", out, code, err)
	}
	// The host's environment is not the guest's.
	if out, _, _ := d.Run(ctx, ExecOptions{Cmd: "/usr/bin/env"}, nil); strings.Contains(out, os.Getenv("HOME")) || strings.Contains(out, "GROUNDSTOP_TEST") {
		t.Errorf("the guest sees the host's environment:\n%s", out)
	}
	// An exit status is the command's own.
	if _, code, err := d.Run(ctx, ExecOptions{Cmd: "/bin/sh", Argv: []string{"-c", "echo oops >&2; exit 7"}}, nil); code != 7 || err == nil || !strings.Contains(err.Error(), "oops") {
		t.Errorf("a failing command: %d, %v", code, err)
	}

	// Input and output larger than any window pass through whole, in both
	// directions, without either side holding it all.
	big := make([]byte, 5<<20)
	rand.Read(big)
	sum := sha256.Sum256(big)
	p, err := d.Exec(ExecOptions{Cmd: "/bin/cat", Stdin: true})
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		p.Write(big)
		p.CloseStdin()
	}()
	back, err := io.ReadAll(p.Stdout())
	if code, werr := p.Wait(); err != nil || werr != nil || code != 0 || !bytes.Equal(back, big) {
		t.Fatalf("5 MiB through cat: %d bytes back, exit %d, %v, %v", len(back), code, err, werr)
	}

	// A file written through the daemon is the same file in the guest.
	if err := d.WriteFile(ctx, "/tmp/upload.bin", bytes.NewReader(big)); err != nil {
		t.Fatal(err)
	}
	out, _, err = d.Run(ctx, ExecOptions{Cmd: "/bin/sh", Argv: []string{"-c", "sha256sum /tmp/upload.bin | cut -d' ' -f1"}}, nil)
	if err != nil || strings.TrimSpace(out) != hex.EncodeToString(sum[:]) {
		t.Fatalf("uploaded file: %q, %v", out, err)
	}
	if err := d.WriteFile(ctx, "/nonexistent-dir/x", strings.NewReader("x")); err == nil {
		t.Error("writing into a folder that does not exist succeeded")
	}

	// A long-running command with input, as an agent is: lines in, lines out.
	p, err = d.Exec(ExecOptions{Cmd: "/bin/sh", Argv: []string{"-c", "while read line; do echo \"got $line\"; done"}, Stdin: true})
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 64)
	for _, word := range []string{"one", "two"} {
		p.Write([]byte(word + "\n"))
		n, err := p.Stdout().Read(buf)
		if err != nil || string(buf[:n]) != "got "+word+"\n" {
			t.Fatalf("line %q came back as %q, %v", word, buf[:n], err)
		}
	}
	p.CloseStdin()
	if code, err := p.Wait(); code != 0 || err != nil {
		t.Errorf("the loop ended with %d, %v", code, err)
	}

	if err := d.Shutdown(ctx); err != nil {
		t.Errorf("shutdown: %v", err)
	}
	select {
	case <-d.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("gondolind did not exit after shutdown")
	}
	if _, err := d.Exec(ExecOptions{Cmd: "/bin/true"}); err == nil {
		t.Error("a command was started on a daemon that has exited")
	}
}

// A body too large for one frame is read by the daemon in pieces. It names
// no position when it carries on after its last piece, which is how it
// reads a request body it forwards.
func TestServeBodyInPieces(t *testing.T) {
	d := &Daemon{bodies: map[uint64]*offered{}}
	if small := d.Body(make([]byte, 3<<20)); small["kind"] != "bytes" {
		t.Fatalf("a 3 MiB body is offered as a stream, which reaches the server chunked: %v", small["kind"])
	}
	data := make([]byte, maxInlineBody+2*pullChunk+100)
	for i := range data {
		data[i] = byte(i % 251)
	}
	ref := d.Body(data)
	if ref["kind"] != "stream" {
		t.Fatalf("a large body: %v", ref)
	}
	stream := ref["stream"].(uint64)

	var got []byte
	for i := 0; ; i++ {
		piece, err := d.serveBody(map[string]any{"stream": stream, "max": uint64(pullChunk)})
		if err != nil {
			t.Fatalf("piece %d: %v", i, err)
		}
		got = append(got, piece["data"].([]byte)...)
		if piece["eof"].(bool) {
			break
		}
		if i > 5 {
			t.Fatal("the body never ended")
		}
	}
	if string(got) != string(data) {
		t.Fatalf("read %d bytes, want the %d that were offered, in order", len(got), len(data))
	}
	if _, err := d.serveBody(map[string]any{"stream": stream}); err == nil {
		t.Error("a body that was read to its end can be read again")
	}

	// A named position is read from, wherever the last piece ended.
	stream = d.Body(data)["stream"].(uint64)
	piece, err := d.serveBody(map[string]any{"stream": stream, "offset": uint64(pullChunk), "max": uint64(10)})
	if err != nil || string(piece["data"].([]byte)) != string(data[pullChunk:pullChunk+10]) || piece["eof"].(bool) {
		t.Fatalf("named position: %v, %v", piece["eof"], err)
	}
	if _, err := d.serveBody(map[string]any{"stream": stream, "offset": uint64(len(data) + 1)}); err == nil {
		t.Error("a position past the end was served")
	}
}
