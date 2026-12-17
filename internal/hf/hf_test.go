package hf

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// hub is a fake Hub serving one repository.
type hub struct {
	files     map[string][]byte
	failEvery int64 // every n-th range request fails half way, when set
	requests  atomic.Int64
	corrupt   bool
}

func (h *hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case strings.HasPrefix(r.URL.Path, "/api/models/org/repo/tree/main"):
		fmt.Fprint(w, "[")
		first := true
		for p, b := range h.files {
			if !first {
				fmt.Fprint(w, ",")
			}
			first = false
			sum := sha256.Sum256(b)
			g := sha1.New()
			fmt.Fprintf(g, "blob %d\x00", len(b))
			g.Write(b)
			if strings.HasSuffix(p, ".json") {
				fmt.Fprintf(w, `{"type":"file","path":%q,"size":%d,"oid":%q}`, p, len(b), hex.EncodeToString(g.Sum(nil)))
			} else {
				fmt.Fprintf(w, `{"type":"file","path":%q,"size":%d,"oid":"x","lfs":{"oid":%q,"size":%d}}`, p, len(b), hex.EncodeToString(sum[:]), len(b))
			}
		}
		fmt.Fprint(w, `,{"type":"directory","path":"sub"},{"type":"file","path":"../evil","size":1}]`)
	case strings.HasPrefix(r.URL.Path, "/org/repo/resolve/main/"):
		p := strings.TrimPrefix(r.URL.Path, "/org/repo/resolve/main/")
		b, ok := h.files[p]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if h.corrupt {
			b = append([]byte("X"), b[1:]...)
		}
		var start, end int
		if _, err := fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-%d", &start, &end); err != nil {
			w.Write(b)
			return
		}
		if end >= len(b) {
			end = len(b) - 1
		}
		n := h.requests.Add(1)
		w.Header().Set("Content-Length", strconv.Itoa(end-start+1))
		w.WriteHeader(http.StatusPartialContent)
		if h.failEvery > 0 && n%h.failEvery == 0 {
			w.Write(b[start : start+(end-start)/2])
			panic(http.ErrAbortHandler)
		}
		w.Write(b[start : end+1])
	default:
		http.NotFound(w, r)
	}
}

func data(n int) []byte {
	b := make([]byte, n)
	rand.New(rand.NewSource(int64(n))).Read(b)
	return b
}

func TestTreeAndDownload(t *testing.T) {
	big := data(chunkSize*2 + 12345)
	h := &hub{files: map[string][]byte{"model.gguf": big, "config.json": []byte(`{"a":1}`)}, failEvery: 3}
	srv := httptest.NewServer(h)
	defer srv.Close()
	c := &Client{Endpoint: srv.URL}
	ctx := context.Background()
	tree, err := c.Tree(ctx, "org/repo", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(tree) != 2 {
		t.Fatalf("tree %+v (a directory or a path with .. was listed)", tree)
	}
	dir := t.TempDir()
	for _, f := range tree {
		var got atomic.Int64
		w := Want{Repo: "org/repo", Path: f.Path, Size: f.Size, SHA256: f.SHA256, GitOID: f.GitOID, Dest: filepath.Join(dir, f.Path)}
		if err := c.Download(ctx, w, func(n int64) { got.Add(n) }); err != nil {
			t.Fatal(f.Path, err)
		}
		if got.Load() != f.Size {
			t.Fatalf("%s: progress said %d of %d", f.Path, got.Load(), f.Size)
		}
		if _, err := os.Stat(w.Dest + ".part"); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("the part file stayed")
		}
	}
	b, _ := os.ReadFile(filepath.Join(dir, "model.gguf"))
	if string(b) != string(big) {
		t.Fatal("the downloaded file differs")
	}
}

func TestCorruptIsDeleted(t *testing.T) {
	good := data(1000)
	sum := sha256.Sum256(good)
	h := &hub{files: map[string][]byte{"m.gguf": good}, corrupt: true}
	srv := httptest.NewServer(h)
	defer srv.Close()
	c := &Client{Endpoint: srv.URL}
	dest := filepath.Join(t.TempDir(), "m.gguf")
	err := c.Download(context.Background(), Want{Repo: "org/repo", Path: "m.gguf", Size: 1000, SHA256: hex.EncodeToString(sum[:]), Dest: dest}, nil)
	if !errors.Is(err, ErrChecksum) {
		t.Fatalf("a corrupt file gave %v", err)
	}
	for _, p := range []string{dest, dest + ".part"} {
		if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s stayed", p)
		}
	}
}

func TestResume(t *testing.T) {
	big := data(chunkSize*3 + 7)
	sum := sha256.Sum256(big)
	h := &hub{files: map[string][]byte{"m.gguf": big}}
	srv := httptest.NewServer(h)
	defer srv.Close()
	c := &Client{Endpoint: srv.URL}
	dest := filepath.Join(t.TempDir(), "m.gguf")
	w := Want{Repo: "org/repo", Path: "m.gguf", Size: int64(len(big)), SHA256: hex.EncodeToString(sum[:]), Dest: dest}
	// An earlier run finished ranges 0 and 2.
	f, _ := os.Create(dest + ".part")
	f.Truncate(w.Size)
	f.WriteAt(big[:chunkSize], 0)
	f.WriteAt(big[2*chunkSize:3*chunkSize], 2*chunkSize)
	f.Close()
	writeRecord(dest+".part.json", w, map[int]bool{0: true, 2: true})
	if err := c.Download(context.Background(), w, nil); err != nil {
		t.Fatal(err)
	}
	if n := h.requests.Load(); n != 2 {
		t.Fatalf("%d ranges fetched, want the 2 missing", n)
	}
}

func TestRefusals(t *testing.T) {
	c := &Client{Endpoint: "http://127.0.0.1:1"}
	ctx := context.Background()
	for _, w := range []Want{
		{Repo: "org/repo", Path: "../x", SHA256: "a", Dest: "/tmp/x"},
		{Repo: "bad", Path: "x", SHA256: "a", Dest: "/tmp/x"},
		{Repo: "org/repo", Path: "x", Dest: "/tmp/x"},
	} {
		if err := c.Download(ctx, w, nil); err == nil {
			t.Fatalf("%+v was accepted", w)
		}
	}
	for _, p := range []string{"a/../b", "/abs", "", "a\\b", ".."} {
		if ValidPath(p) {
			t.Fatalf("%q is a valid path", p)
		}
	}
	if !ValidPath("UD-Q4_K_XL/Qwen4-00001-of-00002.gguf") {
		t.Fatal("a quant folder path was refused")
	}
}

func TestHead(t *testing.T) {
	h := &hub{files: map[string][]byte{"m.gguf": data(5000)}}
	srv := httptest.NewServer(h)
	defer srv.Close()
	c := &Client{Endpoint: srv.URL}
	r, err := c.Head(context.Background(), "org/repo", "", "m.gguf", 100)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(r)
	r.Close()
	if len(b) != 100 {
		t.Fatalf("read %d bytes", len(b))
	}
}

// A server that goes quiet does not hold a download for ever: the request
// is given up after Stall, and the range is asked for again. A server that
// never answers ends the call with ErrStalled.
func TestQuietServerIsGivenUp(t *testing.T) {
	content := data(300_000)
	sum := sha256.Sum256(content)
	var requests atomic.Int64
	hang := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch n := requests.Add(1); {
		case strings.HasPrefix(r.URL.Path, "/api/"):
			// No answer at all, until the client has gone.
			select {
			case <-r.Context().Done():
			case <-hang:
			}
		case n == 1:
			// Half of the file, then nothing.
			w.Header().Set("Content-Length", strconv.Itoa(len(content)))
			w.WriteHeader(http.StatusPartialContent)
			w.Write(content[:len(content)/2])
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
			case <-hang:
			}
		default:
			w.Header().Set("Content-Length", strconv.Itoa(len(content)))
			w.WriteHeader(http.StatusPartialContent)
			w.Write(content)
		}
	}))
	defer srv.Close()
	defer close(hang)
	c := &Client{Endpoint: srv.URL, Stall: 300 * time.Millisecond}
	dest := filepath.Join(t.TempDir(), "model.gguf")
	var got atomic.Int64
	start := time.Now()
	w := Want{Repo: "org/repo", Path: "model.gguf", Size: int64(len(content)), SHA256: hex.EncodeToString(sum[:]), Dest: dest}
	if err := c.Download(context.Background(), w, func(n int64) { got.Add(n) }); err != nil {
		t.Fatalf("a download whose first answer went quiet: %v", err)
	}
	if b, _ := os.ReadFile(dest); string(b) != string(content) || got.Load() != int64(len(content)) || requests.Load() != 2 {
		t.Errorf("the file after a retry: %d bytes, progress %d, %d requests", len(b), got.Load(), requests.Load())
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("giving up took %s", took)
	}

	start = time.Now()
	if _, err := c.Tree(context.Background(), "org/repo", ""); !errors.Is(err, ErrStalled) {
		t.Errorf("a server that never answers: %v", err)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("giving up on no answer took %s", took)
	}
}
