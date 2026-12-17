package recipe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/outback-yak/groundstop/internal/hf"
)

// Pulling a recipe puts its files in the weights store, each verified by
// its checksum, and its runtime in place. A file is taken, in this order,
// from the store itself, from another file of the store with the same
// checksum (another repository can hold the same shard), from a folder the
// user names (--from, for files a script downloaded before), and last from
// the Hub. A file taken from disk is linked, not copied, when it is on the
// same disk, so it costs no space.

// PullOptions say where else files may be found.
type PullOptions struct {
	// From are folders searched, with their subfolders, for a file of the
	// same name and size.
	From []string
	// NoDownload refuses to fetch anything from the network.
	NoDownload bool
	// Runtime installs the recipe's runtime when it is missing.
	Runtime bool
	Log     io.Writer
}

// Pull fetches what a recipe needs.
func (s Store) Pull(ctx context.Context, r *Recipe, opt PullOptions) error {
	log := opt.Log
	if log == nil {
		log = io.Discard
	}
	rts := s.Runtimes()
	rt, err := rts.Find(r.Runtime)
	if err != nil {
		return err
	}
	if rt.External {
		fmt.Fprintf(log, "%s is served by a program of yours at %s; there is nothing to download\n", r.ID, r.URL)
		return nil
	}
	if !rt.IsUser() {
		want := rts.Want(rt)
		if !rts.Installed(rt, want) {
			if !opt.Runtime {
				return fmt.Errorf("%s needs the runtime %s %s, which is not installed; run: groundstop runtime install %s", r.ID, rt.Name, want, rt.Name)
			}
			if opt.NoDownload {
				return fmt.Errorf("the runtime %s %s is not installed and downloads are off", rt.Name, want)
			}
			if err := rts.Install(ctx, rt, want, log); err != nil {
				return err
			}
		}
	}
	index := s.loadIndex()
	var fromFiles map[string][]string // base name -> paths
	for _, f := range r.Files {
		dest := s.FilePath(f)
		if ok, err := s.have(dest, f); err != nil {
			return err
		} else if ok {
			fmt.Fprintf(log, "have %s\n", f.Path)
			index.add(f, dest)
			continue
		}
		if f.SHA256 != "" {
			if src := index.find(f); src != "" && src != dest {
				if err := s.linkVerified(src, dest, f); err == nil {
					fmt.Fprintf(log, "linked %s from %s\n", f.Path, src)
					index.add(f, dest)
					continue
				}
			}
		}
		if len(opt.From) > 0 {
			if fromFiles == nil {
				fromFiles = scan(opt.From)
			}
			done := false
			for _, src := range fromFiles[filepath.Base(f.Path)] {
				if fi, err := os.Stat(src); err != nil || fi.Size() != f.Size {
					continue
				}
				fmt.Fprintf(log, "checking %s\n", src)
				if err := s.linkVerified(src, dest, f); err != nil {
					fmt.Fprintf(log, "  not it: %v\n", err)
					continue
				}
				fmt.Fprintf(log, "linked %s from %s\n", f.Path, src)
				index.add(f, dest)
				done = true
				break
			}
			if done {
				continue
			}
		}
		if opt.NoDownload {
			return fmt.Errorf("%s/%s is not on this computer and downloads are off", f.Repo, f.Path)
		}
		fmt.Fprintf(log, "downloading %s/%s (%s)\n", f.Repo, f.Path, human(f.Size))
		if err := s.download(ctx, f, dest, log); err != nil {
			return err
		}
		index.add(f, dest)
	}
	if err := index.save(); err != nil {
		fmt.Fprintf(log, "warning: the weights index was not saved: %v\n", err)
	}
	fmt.Fprintf(log, "%s is ready\n", r.ID)
	return nil
}

// have reports whether dest is the file, checking its checksum once and
// remembering that it did (a 25 GB shard takes ~15 s to hash).
func (s Store) have(dest string, f FileRef) (bool, error) {
	fi, err := os.Stat(dest)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if fi.Size() != f.Size {
		return false, nil
	}
	if s.verifiedBefore(dest, fi, f) {
		return true, nil
	}
	if err := hf.Verify(dest, f.SHA256, f.GitOID, f.Size); err != nil {
		return false, nil
	}
	s.markVerified(dest, fi, f)
	return true, nil
}

// linkVerified checks src and links (or copies) it to dest.
func (s Store) linkVerified(src, dest string, f FileRef) error {
	if err := hf.Verify(src, f.SHA256, f.GitOID, f.Size); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	os.Remove(dest)
	if err := os.Link(src, dest); err != nil {
		if err := copyFile(src, dest, 0o644); err != nil {
			return err
		}
	}
	if fi, err := os.Stat(dest); err == nil {
		s.markVerified(dest, fi, f)
	}
	return nil
}

func (s Store) download(ctx context.Context, f FileRef, dest string, log io.Writer) error {
	c := hf.FromEnv()
	var got atomic.Int64
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		t := time.NewTicker(10 * time.Second)
		defer t.Stop()
		last, lastAt := int64(0), time.Now()
		for {
			select {
			case <-stop:
				return
			case now := <-t.C:
				n := got.Load()
				rate := float64(n-last) / now.Sub(lastAt).Seconds()
				last, lastAt = n, now
				fmt.Fprintf(log, "  %s of %s, %.1f MB/s\n", human(n), human(f.Size), rate/1e6)
			}
		}
	}()
	err := c.Download(ctx, hf.Want{Repo: f.Repo, Revision: f.Revision, Path: f.Path, Size: f.Size, SHA256: f.SHA256, GitOID: f.GitOID, Dest: dest},
		func(n int64) { got.Add(n) })
	close(stop)
	wg.Wait()
	if err != nil {
		return err
	}
	if fi, err := os.Stat(dest); err == nil {
		s.markVerified(dest, fi, f)
	}
	return nil
}

// scan lists the regular files under folders by base name. Hidden folders
// are skipped.
func scan(dirs []string) map[string][]string {
	out := map[string][]string{}
	for _, d := range dirs {
		_ = filepath.WalkDir(d, func(p string, e fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if e.IsDir() && p != d && len(e.Name()) > 0 && e.Name()[0] == '.' {
				return filepath.SkipDir
			}
			if e.Type().IsRegular() {
				out[e.Name()] = append(out[e.Name()], p)
			}
			return nil
		})
	}
	return out
}

// ---- The weights index: which checksums are where, and which files were
// verified as they are now. ----

type weightsIndex struct {
	path string
	// BySHA maps a sha256 to a file of the store that has it.
	BySHA map[string]string `json:"by_sha256"`
	dirty bool
}

func (s Store) indexPath() string { return filepath.Join(s.WeightsDir(), ".index.json") }

func (s Store) loadIndex() *weightsIndex {
	ix := &weightsIndex{path: s.indexPath(), BySHA: map[string]string{}}
	if b, err := os.ReadFile(ix.path); err == nil {
		_ = json.Unmarshal(b, ix)
		if ix.BySHA == nil {
			ix.BySHA = map[string]string{}
		}
	}
	return ix
}

func (ix *weightsIndex) find(f FileRef) string {
	p := ix.BySHA[f.SHA256]
	if p == "" {
		return ""
	}
	if fi, err := os.Stat(p); err != nil || fi.Size() != f.Size {
		return ""
	}
	return p
}

func (ix *weightsIndex) add(f FileRef, p string) {
	if f.SHA256 != "" && ix.BySHA[f.SHA256] != p {
		ix.BySHA[f.SHA256] = p
		ix.dirty = true
	}
}

func (ix *weightsIndex) save() error {
	if !ix.dirty {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(ix.path), 0o755); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(ix, "", "  ")
	tmp := ix.path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, ix.path)
}

// A file verified once is not hashed again while its size and time of
// change stay the same. The mark is a small file beside the store's index.
func (s Store) markPath(dest string) string {
	rel, err := filepath.Rel(s.WeightsDir(), dest)
	if err != nil {
		rel = filepath.Base(dest)
	}
	return filepath.Join(s.WeightsDir(), ".verified", rel+".json")
}

type mark struct {
	Size    int64  `json:"size"`
	ModTime int64  `json:"mtime_ns"`
	SHA256  string `json:"sha256,omitempty"`
	GitOID  string `json:"git_oid,omitempty"`
}

func (s Store) verifiedBefore(dest string, fi os.FileInfo, f FileRef) bool {
	b, err := os.ReadFile(s.markPath(dest))
	if err != nil {
		return false
	}
	var m mark
	return json.Unmarshal(b, &m) == nil && m.Size == fi.Size() && m.ModTime == fi.ModTime().UnixNano() && m.SHA256 == f.SHA256 && m.GitOID == f.GitOID
}

func (s Store) markVerified(dest string, fi os.FileInfo, f FileRef) {
	p := s.markPath(dest)
	if os.MkdirAll(filepath.Dir(p), 0o755) != nil {
		return
	}
	b, _ := json.Marshal(mark{Size: fi.Size(), ModTime: fi.ModTime().UnixNano(), SHA256: f.SHA256, GitOID: f.GitOID})
	_ = os.WriteFile(p, b, 0o644)
}

// Verified reports whether every file of a recipe is in the store and was
// verified as it is now; it hashes nothing.
func (s Store) Verified(r *Recipe) bool {
	for _, f := range r.Files {
		dest := s.FilePath(f)
		fi, err := os.Stat(dest)
		if err != nil || fi.Size() != f.Size || !s.verifiedBefore(dest, fi, f) {
			return false
		}
	}
	return true
}

// RemoveFiles deletes a recipe's files from the store, except those
// another recipe of the list still uses. It returns the bytes freed (a
// linked file frees nothing while its other name remains).
func (s Store) RemoveFiles(r *Recipe, all []*Recipe) (int64, error) {
	used := map[string]bool{}
	for _, o := range all {
		if o.ID == r.ID {
			continue
		}
		for _, f := range o.Files {
			used[s.FilePath(f)] = true
		}
	}
	var freed int64
	for _, f := range r.Files {
		p := s.FilePath(f)
		if used[p] {
			continue
		}
		for _, q := range []string{p, p + ".part", p + ".part.json", s.markPath(p)} {
			if fi, err := os.Stat(q); err == nil {
				if err := os.Remove(q); err != nil {
					return freed, err
				}
				if q == p {
					freed += fi.Size()
				}
			}
		}
	}
	return freed, nil
}

func human(n int64) string {
	switch {
	case n >= 1e9:
		return fmt.Sprintf("%.2f GB", float64(n)/1e9)
	case n >= 1e6:
		return fmt.Sprintf("%.1f MB", float64(n)/1e6)
	}
	return fmt.Sprintf("%d B", n)
}
