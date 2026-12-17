package workspace

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// BaselineFile is the baseline's name inside the sandbox directory.
const BaselineFile = "baseline.json"

// maxBaselineBytes bounds the baseline file a reader accepts. The baseline
// is written by the host, so this only guards against a damaged file.
const maxBaselineBytes = 512 << 20

// Entry is one path of the baseline.
type Entry struct {
	Path string `json:"path"`
	// Type is "file", "dir" or "link".
	Type string      `json:"type"`
	Size int64       `json:"size,omitempty"`
	Mode fs.FileMode `json:"mode"`
	// Sig is what was there: "file:<sha256>", "link:<target>" or "dir".
	Sig string `json:"sig"`
}

// Baseline is what was copied into the guest, as the host read it from its
// own files (SPEC 6.1). Applying a change updates the entries it wrote, so
// the baseline is always what the project folder and the guest last agreed
// on.
type Baseline struct {
	V    int    `json:"v"`
	Root string `json:"root"`
	Made string `json:"made"`
	// Entries are sorted by path.
	Entries []Entry `json:"entries"`

	index map[string]int
}

// MakeBaseline walks root the way the driver copies it in: regular files,
// folders and links, nothing else, links not followed, and nothing the
// rules exclude.
func MakeBaseline(root string, rules Rules) (*Baseline, error) {
	fi, err := os.Lstat(root)
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() {
		return nil, fmt.Errorf("the project folder %s is not a folder", root)
	}
	b := &Baseline{V: 1, Root: root, Made: time.Now().UTC().Format(time.RFC3339Nano)}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil || rel == "." {
			return err
		}
		rel = filepath.ToSlash(rel)
		if class, _ := rules.Classify(rel); class == Excluded {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		e := Entry{Path: rel, Mode: info.Mode()}
		switch {
		case info.Mode().IsRegular():
			sum, err := hashFile(path, info, nil)
			if err != nil {
				return err
			}
			e.Type, e.Size, e.Sig = "file", info.Size(), fileSig(sum)
		case info.IsDir():
			e.Type, e.Sig = "dir", sigDir
		case info.Mode()&fs.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			e.Type, e.Sig = "link", linkSig(target)
		default:
			return nil // sockets, devices: not copied in
		}
		b.Entries = append(b.Entries, e)
		return nil
	})
	if err != nil {
		return nil, err
	}
	b.reindex()
	return b, nil
}

func (b *Baseline) reindex() {
	kept := b.Entries[:0]
	for _, e := range b.Entries {
		if e.Type != "" { // removed by set
			kept = append(kept, e)
		}
	}
	b.Entries = kept
	sort.Slice(b.Entries, func(i, j int) bool { return b.Entries[i].Path < b.Entries[j].Path })
	b.index = make(map[string]int, len(b.Entries))
	for i, e := range b.Entries {
		b.index[e.Path] = i
	}
}

// Get returns the entry for a path.
func (b *Baseline) Get(p string) (Entry, bool) {
	i, ok := b.index[p]
	if !ok || b.Entries[i].Type == "" {
		return Entry{}, false
	}
	return b.Entries[i], true
}

// set records what the host now has at a path after an apply; a nil entry
// removes it. The entries are put in order again when the baseline is
// written.
func (b *Baseline) set(p string, e *Entry) {
	i, ok := b.index[p]
	switch {
	case e == nil && ok:
		b.Entries[i].Type = ""
	case e == nil:
	case ok:
		b.Entries[i] = *e
	default:
		b.Entries = append(b.Entries, *e)
		b.index[p] = len(b.Entries) - 1
	}
}

// Files counts the regular files and their bytes.
func (b *Baseline) Files() (n int, bytes int64) {
	for _, e := range b.Entries {
		if e.Type == "file" { // removed entries have no type
			n++
			bytes += e.Size
		}
	}
	return n, bytes
}

// Write stores the baseline in the sandbox directory.
func (b *Baseline) Write(dir string) error {
	b.reindex()
	return writeJSON(filepath.Join(dir, BaselineFile), b)
}

// ErrNoBaseline means the sandbox has no baseline: its workspace was never
// copied in, or it shares the folder live.
var ErrNoBaseline = errors.New("this sandbox has no baseline: its workspace was not copied in")

// ReadBaseline reads the baseline of a sandbox directory.
func ReadBaseline(dir string) (*Baseline, error) {
	var b Baseline
	if err := readJSON(filepath.Join(dir, BaselineFile), maxBaselineBytes, &b); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, ErrNoBaseline
		}
		return nil, err
	}
	b.reindex()
	return &b, nil
}

// HasBaseline reports whether a sandbox directory has a baseline.
func HasBaseline(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, BaselineFile))
	return err == nil
}

// writeJSON writes v to path so that a reader sees the old content or the
// new, never part of either.
func writeJSON(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func readJSON(path string, max int64, v any) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() || fi.Size() > max {
		return fmt.Errorf("%s is not a plain file of a sensible size", path)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}
