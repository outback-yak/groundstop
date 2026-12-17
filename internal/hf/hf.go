// Package hf talks to the Hugging Face Hub: it lists a repository's files
// with the checksums the Hub publishes, reads the start of a file without
// downloading it, and downloads a file in parallel ranges, resuming what an
// earlier run left and refusing a file whose checksum is wrong.
//
// Why the downloader verifies, measured
// (2026-09-22): aria2 with sixteen ranges produced a 5 GB shard of exactly
// the right size and the wrong contents, and neither llama.cpp nor MLX
// noticed; they load such a file and produce garbage.
package hf

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// DefaultEndpoint is the Hub. HF_ENDPOINT changes it, as for Hugging
// Face's own tools.
const DefaultEndpoint = "https://huggingface.co"

// Client is a Hub client. The zero value uses the Hub and no token.
type Client struct {
	Endpoint string
	// Token is sent as a bearer token when set. The Hub throttles
	// anonymous downloads of popular files.
	Token string
	HTTP  *http.Client
	// Stall is how long the Hub may send nothing, before an answer's first
	// byte or between two of its pieces, before the request is given up.
	// DefaultStall when zero. There is no limit on a whole request: a file
	// of tens of GB takes as long as it takes.
	Stall time.Duration
}

// DefaultStall is how long a request waits on a server that sends nothing.
const DefaultStall = 60 * time.Second

// ErrStalled is what a request ends with when the server went quiet.
var ErrStalled = errors.New("the server sent nothing for too long")

// FromEnv returns a client configured by HF_ENDPOINT and HF_TOKEN (or the
// file HF_TOKEN_FILE names).
func FromEnv() *Client {
	c := &Client{Endpoint: os.Getenv("HF_ENDPOINT"), Token: os.Getenv("HF_TOKEN")}
	if c.Token == "" {
		if p := os.Getenv("HF_TOKEN_FILE"); p != "" {
			if b, err := os.ReadFile(p); err == nil {
				c.Token = strings.TrimSpace(string(b))
			}
		}
	}
	return c
}

func (c *Client) endpoint() string {
	if c.Endpoint != "" {
		return strings.TrimRight(c.Endpoint, "/")
	}
	return DefaultEndpoint
}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 0}
}

var repoShape = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,95}/[A-Za-z0-9][A-Za-z0-9_.-]{0,95}$`)

// ValidRepo reports whether s is "owner/name".
func ValidRepo(s string) bool { return repoShape.MatchString(s) && !strings.Contains(s, "..") }

// ValidPath reports whether p is a file path inside a repository: relative,
// clean, without "..".
func ValidPath(p string) bool {
	if p == "" || strings.HasPrefix(p, "/") || strings.Contains(p, "\\") || len(p) > 512 {
		return false
	}
	return path.Clean(p) == p && !strings.HasPrefix(p, "../") && p != ".." && !strings.Contains(p, "/../")
}

// File is one file of a repository.
type File struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
	// SHA256 is the checksum of a file stored with Git LFS (every large
	// file). GitOID is the git blob id of any file, which is how a small
	// file kept in git itself is checked.
	SHA256 string `json:"sha256,omitempty"`
	GitOID string `json:"git_oid,omitempty"`
}

func (c *Client) get(ctx context.Context, u string, header map[string]string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "groundstop")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	return Do(c.http(), req, c.Stall)
}

// Do makes a request and gives it up when the server sends nothing for
// stall (DefaultStall when zero): before the answer's first byte, or
// between two pieces of its body. A connection that goes quiet would
// otherwise hold a download, or a command that waits on it, for ever:
// nothing else ends a request. The watch runs while the answer's head is
// awaited and while a read of its body waits, not while the caller is busy
// with what it read. Such an end is ErrStalled.
func Do(client *http.Client, req *http.Request, stall time.Duration) (*http.Response, error) {
	if stall <= 0 {
		stall = DefaultStall
	}
	ctx, cancel := context.WithCancel(req.Context())
	w := &watch{cancel: cancel, stall: stall}
	w.timer = time.AfterFunc(stall, w.fire)
	resp, err := client.Do(req.WithContext(ctx))
	w.timer.Stop()
	if err != nil {
		cancel()
		if w.fired.Load() {
			return nil, fmt.Errorf("%s: %w (%s)", req.URL.Host, ErrStalled, stall)
		}
		return nil, err
	}
	w.body = resp.Body
	resp.Body = w
	return resp, nil
}

// watch is an answer's body that gives up when a read waits longer than
// stall.
type watch struct {
	body   io.ReadCloser
	cancel context.CancelFunc
	stall  time.Duration
	timer  *time.Timer
	fired  atomic.Bool
}

func (w *watch) fire() { w.fired.Store(true); w.cancel() }

func (w *watch) Read(p []byte) (int, error) {
	w.timer.Reset(w.stall)
	n, err := w.body.Read(p)
	w.timer.Stop()
	if err != nil && err != io.EOF && w.fired.Load() {
		err = fmt.Errorf("%w (%s)", ErrStalled, w.stall)
	}
	return n, err
}

func (w *watch) Close() error {
	w.timer.Stop()
	err := w.body.Close()
	w.cancel()
	return err
}

func status(resp *http.Response, what string) error {
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return fmt.Errorf("%s: not found on the Hub (a private or gated repository needs HF_TOKEN)", what)
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return fmt.Errorf("%s: the Hub refused access (%s); a gated repository needs HF_TOKEN and its terms accepted on the Hub", what, resp.Status)
	case resp.StatusCode >= 300:
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return fmt.Errorf("%s: %s %s", what, resp.Status, strings.TrimSpace(string(b)))
	}
	return nil
}

func rev(r string) string {
	if r == "" {
		return "main"
	}
	return r
}

// Tree lists every file of a repository at a revision ("" is main).
func (c *Client) Tree(ctx context.Context, repo, revision string) ([]File, error) {
	if !ValidRepo(repo) {
		return nil, fmt.Errorf("%q is not a repository name (owner/name)", repo)
	}
	u := fmt.Sprintf("%s/api/models/%s/tree/%s?recursive=true", c.endpoint(), repo, url.PathEscape(rev(revision)))
	var out []File
	for u != "" {
		resp, err := c.get(ctx, u, nil)
		if err != nil {
			return nil, err
		}
		if err := status(resp, repo); err != nil {
			resp.Body.Close()
			return nil, err
		}
		var page []struct {
			Type string `json:"type"`
			Path string `json:"path"`
			Size int64  `json:"size"`
			OID  string `json:"oid"`
			LFS  *struct {
				OID  string `json:"oid"`
				Size int64  `json:"size"`
			} `json:"lfs"`
		}
		err = json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(&page)
		next := nextLink(resp.Header.Get("Link"))
		resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("%s: reading the file list: %w", repo, err)
		}
		for _, e := range page {
			if e.Type != "file" || !ValidPath(e.Path) {
				continue
			}
			f := File{Path: e.Path, Size: e.Size, GitOID: e.OID}
			if e.LFS != nil {
				f.SHA256 = strings.ToLower(e.LFS.OID)
				if e.LFS.Size > 0 {
					f.Size = e.LFS.Size
				}
			}
			out = append(out, f)
		}
		u = next
	}
	return out, nil
}

var linkNext = regexp.MustCompile(`<([^>]+)>;\s*rel="next"`)

func nextLink(h string) string {
	if m := linkNext.FindStringSubmatch(h); m != nil {
		return m[1]
	}
	return ""
}

// Commit returns the commit a revision ("" is main) is at now, so a
// recipe can pin it.
func (c *Client) Commit(ctx context.Context, repo string) (string, error) {
	if !ValidRepo(repo) {
		return "", fmt.Errorf("%q is not a repository name (owner/name)", repo)
	}
	resp, err := c.get(ctx, c.endpoint()+"/api/models/"+repo+"/revision/main", nil)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if err := status(resp, repo); err != nil {
		return "", err
	}
	var out struct {
		SHA string `json:"sha"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&out); err != nil {
		return "", err
	}
	if !regexp.MustCompile(`^[0-9a-f]{40}$`).MatchString(out.SHA) {
		return "", fmt.Errorf("%s: the Hub gave no commit", repo)
	}
	return out.SHA, nil
}

// Model is one repository a search found.
type Model struct {
	ID           string `json:"id"`
	LastModified string `json:"lastModified"`
	Downloads    int64  `json:"downloads"`
}

// Search lists repositories whose name contains query, newest first, at
// most limit of them; author narrows it to one owner.
func (c *Client) Search(ctx context.Context, author, query string, limit int) ([]Model, error) {
	q := url.Values{"search": {query}, "sort": {"lastModified"}, "direction": {"-1"}, "limit": {strconv.Itoa(limit)}}
	if author != "" {
		q.Set("author", author)
	}
	resp, err := c.get(ctx, c.endpoint()+"/api/models?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if err := status(resp, "search"); err != nil {
		return nil, err
	}
	var out []Model
	return out, json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&out)
}

func (c *Client) fileURL(repo, revision, p string) string {
	parts := strings.Split(p, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return fmt.Sprintf("%s/%s/resolve/%s/%s", c.endpoint(), repo, url.PathEscape(rev(revision)), strings.Join(parts, "/"))
}

// Head opens the first max bytes of a file for reading, without
// downloading the rest. The caller closes it.
func (c *Client) Head(ctx context.Context, repo, revision, p string, max int64) (io.ReadCloser, error) {
	if !ValidRepo(repo) || !ValidPath(p) {
		return nil, fmt.Errorf("%s/%s is not a file of a repository", repo, p)
	}
	resp, err := c.get(ctx, c.fileURL(repo, revision, p), map[string]string{"Range": fmt.Sprintf("bytes=0-%d", max-1)})
	if err != nil {
		return nil, err
	}
	if err := status(resp, repo+"/"+p); err != nil {
		resp.Body.Close()
		return nil, err
	}
	return struct {
		io.Reader
		io.Closer
	}{io.LimitReader(resp.Body, max), resp.Body}, nil
}

// Progress is told how many more bytes arrived.
type Progress func(n int64)

// chunkSize and workers set how a file is fetched: in 64 MiB ranges, eight
// at a time. One connection to the Hub's CDN gave ~2.5 MB/s on this
// project's network; eight to sixteen gave 13-85 MB/s.
const (
	chunkSize = 64 << 20
	workers   = 8
	retries   = 5
)

// ErrChecksum is returned for a downloaded file whose checksum is not the
// one asked for. The file is deleted.
var ErrChecksum = errors.New("checksum mismatch")

// Want is a file to download: where it is, where it goes, and how it is
// checked. SHA256 or GitOID must be set; a file nothing checks is refused.
type Want struct {
	Repo, Revision, Path string
	Size                 int64
	SHA256, GitOID       string
	Dest                 string
}

// Download fetches a file to w.Dest. It writes Dest+".part" and a record
// of the finished ranges beside it, so a run that is stopped resumes, then
// verifies the whole file and renames it into place. A Dest that is there
// already and has the right size is verified and kept.
func (c *Client) Download(ctx context.Context, w Want, progress Progress) error {
	if !ValidRepo(w.Repo) || !ValidPath(w.Path) {
		return fmt.Errorf("%s/%s is not a file of a repository", w.Repo, w.Path)
	}
	if w.SHA256 == "" && w.GitOID == "" {
		return fmt.Errorf("%s: no checksum to verify it by", w.Path)
	}
	if progress == nil {
		progress = func(int64) {}
	}
	if fi, err := os.Stat(w.Dest); err == nil && fi.Size() == w.Size {
		if err := Verify(w.Dest, w.SHA256, w.GitOID, w.Size); err == nil {
			progress(w.Size)
			return nil
		}
		os.Remove(w.Dest)
	}
	if err := os.MkdirAll(filepath.Dir(w.Dest), 0o755); err != nil {
		return err
	}
	part, record := w.Dest+".part", w.Dest+".part.json"
	done := readRecord(record, w)
	f, err := os.OpenFile(part, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := f.Truncate(w.Size); err != nil {
		return err
	}
	chunks := int((w.Size + chunkSize - 1) / chunkSize)
	if w.Size == 0 {
		chunks = 0
	}
	var mu sync.Mutex
	todo := make(chan int)
	errs := make(chan error, workers)
	for i := 0; i < chunks; i++ {
		if done[i] {
			progress(chunkLen(i, w.Size))
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	n := workers
	if chunks < n {
		n = chunks
	}
	for k := 0; k < n; k++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range todo {
				if err := c.fetch(ctx, w, f, i, progress); err != nil {
					errs <- err
					cancel()
					return
				}
				mu.Lock()
				done[i] = true
				writeRecord(record, w, done)
				mu.Unlock()
			}
		}()
	}
	go func() {
		defer close(todo)
		for i := 0; i < chunks; i++ {
			if done[i] {
				continue
			}
			select {
			case todo <- i:
			case <-ctx.Done():
				return
			}
		}
	}()
	wg.Wait()
	close(errs)
	if err := <-errs; err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := Verify(part, w.SHA256, w.GitOID, w.Size); err != nil {
		os.Remove(part)
		os.Remove(record)
		return fmt.Errorf("%s: %w; the file was deleted, run the download again", w.Path, err)
	}
	os.Remove(record)
	return os.Rename(part, w.Dest)
}

func chunkLen(i int, size int64) int64 {
	start := int64(i) * chunkSize
	if end := start + chunkSize; end < size {
		return chunkSize
	}
	return size - start
}

// fetch writes one range of the file, retrying a few times.
func (c *Client) fetch(ctx context.Context, w Want, f *os.File, i int, progress Progress) error {
	start := int64(i) * chunkSize
	length := chunkLen(i, w.Size)
	var last error
	for attempt := 0; attempt < retries; attempt++ {
		if attempt > 0 {
			select {
			case <-time.After(time.Duration(attempt*attempt) * time.Second):
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		resp, err := c.get(ctx, c.fileURL(w.Repo, w.Revision, w.Path), map[string]string{"Range": fmt.Sprintf("bytes=%d-%d", start, start+length-1)})
		if err != nil {
			last = err
			continue
		}
		if resp.StatusCode != http.StatusPartialContent && !(resp.StatusCode == http.StatusOK && start == 0 && length == w.Size) {
			last = status(resp, w.Path)
			if last == nil {
				last = fmt.Errorf("%s: the server did not send the range asked for (%s)", w.Path, resp.Status)
			}
			resp.Body.Close()
			if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
				return last
			}
			continue
		}
		written, err := copyAt(f, start, io.LimitReader(resp.Body, length), progress)
		resp.Body.Close()
		if err == nil && written == length {
			return nil
		}
		progress(-written)
		if err == nil {
			err = fmt.Errorf("%s: a range ended after %d of %d bytes", w.Path, written, length)
		}
		last = err
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return last
}

func copyAt(f *os.File, off int64, r io.Reader, progress Progress) (int64, error) {
	buf := make([]byte, 1<<20)
	var total int64
	for {
		n, err := r.Read(buf)
		if n > 0 {
			if _, werr := f.WriteAt(buf[:n], off+total); werr != nil {
				return total, werr
			}
			total += int64(n)
			progress(int64(n))
		}
		if err == io.EOF {
			return total, nil
		}
		if err != nil {
			return total, err
		}
	}
}

type record struct {
	SHA256 string `json:"sha256"`
	GitOID string `json:"git_oid"`
	Size   int64  `json:"size"`
	Done   []int  `json:"done"`
}

// readRecord returns the ranges an earlier run finished, when it was a run
// for the same file.
func readRecord(p string, w Want) map[int]bool {
	done := map[int]bool{}
	b, err := os.ReadFile(p)
	if err != nil {
		return done
	}
	var r record
	if json.Unmarshal(b, &r) != nil || r.SHA256 != w.SHA256 || r.GitOID != w.GitOID || r.Size != w.Size {
		return done
	}
	for _, i := range r.Done {
		done[i] = true
	}
	return done
}

func writeRecord(p string, w Want, done map[int]bool) {
	r := record{SHA256: w.SHA256, GitOID: w.GitOID, Size: w.Size}
	for i := range done {
		r.Done = append(r.Done, i)
	}
	b, _ := json.Marshal(r)
	tmp := p + ".tmp"
	if os.WriteFile(tmp, b, 0o644) == nil {
		os.Rename(tmp, p)
	}
}

// Verify checks a file on disk against a sha256 or a git blob id, and its
// size when size is not negative.
func Verify(p, sha, gitOID string, size int64) error {
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	if size >= 0 && fi.Size() != size {
		return fmt.Errorf("%w: %d bytes, not %d", ErrChecksum, fi.Size(), size)
	}
	if sha != "" {
		h := sha256.New()
		if _, err := io.Copy(h, f); err != nil {
			return err
		}
		if got := hex.EncodeToString(h.Sum(nil)); got != strings.ToLower(sha) {
			return fmt.Errorf("%w: sha256 %s, not %s", ErrChecksum, got, sha)
		}
		return nil
	}
	if gitOID != "" {
		h := sha1.New()
		fmt.Fprintf(h, "blob %d\x00", fi.Size())
		if _, err := io.Copy(h, f); err != nil {
			return err
		}
		if got := hex.EncodeToString(h.Sum(nil)); got != strings.ToLower(gitOID) {
			return fmt.Errorf("%w: git blob %s, not %s", ErrChecksum, got, gitOID)
		}
		return nil
	}
	return errors.New("nothing to verify the file by")
}

// SHA256File returns a file's sha256.
func SHA256File(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
