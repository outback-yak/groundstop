package workspace

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/store"
)

// Where change sets and backups live in a sandbox directory.
const (
	ChangesDir = "changes"
	BackupsDir = "backups"
	recordName = "changeset.json"
	stateName  = "state.json" // in ChangesDir
)

// Bounds on what the API hands out (docs/API.md).
const (
	MaxListed    = 2000
	MaxText      = 256 << 10
	MaxFileBytes = 8 << 20
)

// Bounds on what a collection takes from the guest, beyond the driver's.
const (
	maxCollectEntries = 250000
	maxDepth          = 256
	maxDiscarded      = 100000
	maxDroppedListed  = 100
)

// Statuses of a changed file.
const (
	StatusAdded    = "added"
	StatusModified = "modified"
	StatusDeleted  = "deleted"
)

// Errors a caller turns into answers (see APIError).
var (
	ErrStale      = errors.New("that change set is not the pending one; see the pending one with: groundstop sandbox diff")
	ErrNoSuchPath = errors.New("the change set has no such path")
	ErrTooLarge   = errors.New("the file is larger than can be shown")
	ErrBadPath    = errors.New("a path must be relative and stay inside the workspace")
	ErrNoContent  = errors.New("that side of the file has no content to show")
)

// fileRecord is one changed path of a change set.
type fileRecord struct {
	Path    string `json:"path"`
	Status  string `json:"status"`
	Size    int64  `json:"size"`
	Binary  bool   `json:"binary"`
	Held    bool   `json:"held"`
	Never   bool   `json:"never,omitempty"`
	HeldWhy string `json:"held_why,omitempty"`
	// Embedded says the path is one of git's own files in a folder of the
	// guest's tree that git would take for a repository. It is held for
	// that, whatever its name: only the whole tree shows it.
	Embedded    bool   `json:"embedded,omitempty"`
	Conflict    bool   `json:"conflict"`
	ConflictWhy string `json:"conflict_why,omitempty"`
	// Old is the baseline's signature for the path, "" for an added file.
	// New is the SHA-256 of the new content, "" for a deletion.
	Old string `json:"old,omitempty"`
	New string `json:"new,omitempty"`
	// OldStored says the project's file as it was at collection is kept, for
	// the diff.
	OldStored bool `json:"old_stored,omitempty"`
	// Exec says the guest's file can be run. ExecChanged says the file that
	// was copied in could not, or the other way round; a file can be modified
	// in nothing but this. Nothing else of a file's mode comes out of a guest.
	Exec        bool `json:"exec,omitempty"`
	ExecChanged bool `json:"exec_changed,omitempty"`
}

// discardKey is what a discarded change is remembered by: the new content
// and whether it can be run, "-" for a deletion.
func discardKey(f fileRecord) string {
	switch {
	case f.Status == StatusDeleted:
		return "-"
	case f.ExecChanged && f.Exec:
		return f.New + "+x"
	case f.ExecChanged:
		return f.New + "-x"
	}
	return f.New
}

// executable reports whether a file of this mode can be run by anyone.
func executable(mode fs.FileMode) bool { return mode&0o111 != 0 }

// record is a change set as kept on disk, in changes/<n>/changeset.json,
// with the new content under new/ and the project's old content under old/.
type record struct {
	V         int          `json:"v"`
	N         int          `json:"n"`
	Collected string       `json:"collected"`
	Reason    string       `json:"reason"`
	Files     []fileRecord `json:"files"`
	// Dropped are paths of the guest's workspace that were refused, with
	// why. The names are the guest's, cut short.
	Dropped      []string `json:"dropped,omitempty"`
	DroppedCount int      `json:"dropped_count,omitempty"`
}

// wsState is what outlives one change set: the last number used, how many
// files were applied over the sandbox's life, and what the user discarded
// (path to new content hash, "-" for a deletion), so a discarded change is
// not offered again while the guest keeps it as it was.
type wsState struct {
	LastN     int               `json:"last_n"`
	Applied   int               `json:"applied"`
	Discarded map[string]string `json:"discarded,omitempty"`
}

// Workspace is the workspace of one sandbox: its directory on the host and
// its project folder. Its methods are not safe for concurrent use; the
// caller makes them one at a time per sandbox (the supervisor's own order,
// or the sandbox lock).
type Workspace struct {
	dir   string
	root  string
	rules Rules
	now   func() time.Time
}

// New returns the workspace of the sandbox in dir, whose project folder is
// root.
func New(dir, root string, rules Rules) *Workspace {
	return &Workspace{dir: dir, root: root, rules: rules, now: time.Now}
}

func (w *Workspace) changesDir() string                { return filepath.Join(w.dir, ChangesDir) }
func (w *Workspace) setDir(n int) string               { return filepath.Join(w.changesDir(), strconv.Itoa(n)) }
func contentPath(set, side, p string) string           { return filepath.Join(set, side, filepath.FromSlash(p)) }
func (w *Workspace) statePath() string                 { return filepath.Join(w.changesDir(), stateName) }
func (w *Workspace) classify(p string) (Class, string) { return w.rules.Classify(p) }

func (w *Workspace) readState() wsState {
	var st wsState
	_ = readJSON(w.statePath(), 64<<20, &st)
	if st.Discarded == nil {
		st.Discarded = map[string]string{}
	}
	return st
}

func (w *Workspace) writeState(st wsState) error {
	if err := os.MkdirAll(w.changesDir(), 0o700); err != nil {
		return err
	}
	if len(st.Discarded) > maxDiscarded {
		st.Discarded = nil // forgetting only means offering them again
	}
	return writeJSON(w.statePath(), st)
}

// pending reads the pending change set, or nil when there is none.
func (w *Workspace) pending() (*record, error) {
	entries, err := os.ReadDir(w.changesDir())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	best := 0
	for _, e := range entries {
		if n, err := strconv.Atoi(e.Name()); err == nil && n > best && e.IsDir() && strconv.Itoa(n) == e.Name() {
			best = n
		}
	}
	if best == 0 {
		return nil, nil
	}
	var rec record
	if err := readJSON(filepath.Join(w.setDir(best), recordName), 512<<20, &rec); err != nil {
		return nil, err
	}
	if rec.N != best {
		return nil, fmt.Errorf("change set %d is damaged", best)
	}
	return &rec, nil
}

// removeOtherSets deletes every change set but keep (0 deletes all), and
// leftovers of a collection that did not finish.
func (w *Workspace) removeOtherSets(keep int) error {
	entries, err := os.ReadDir(w.changesDir())
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	for _, e := range entries {
		name := e.Name()
		if name == stateName || name == strconv.Itoa(keep) {
			continue
		}
		if _, err := strconv.Atoi(name); err == nil || strings.HasPrefix(name, ".building-") {
			if err := os.RemoveAll(filepath.Join(w.changesDir(), name)); err != nil {
				return err
			}
		}
	}
	return nil
}

// Status is the sandbox's Changes state as the files on disk say it is.
func (w *Workspace) Status() (store.ChangesStatus, error) {
	st := w.readState()
	out := store.ChangesStatus{Applied: st.Applied}
	rec, err := w.pending()
	if err != nil || rec == nil {
		return out, err
	}
	out.N, out.Collected, out.Pending = rec.N, rec.Collected, len(rec.Files)
	for _, f := range rec.Files {
		if f.Held {
			out.Held++
		}
		if f.Conflict {
			out.Conflicts++
		}
	}
	return out, nil
}

// Listing is the pending change set as GET changes answers it.
func (w *Workspace) Listing() (api.ChangeSet, error) {
	out := api.ChangeSet{Files: []api.ChangeFile{}}
	rec, err := w.pending()
	if err != nil || rec == nil {
		return out, err
	}
	out.N, out.Collected = rec.N, rec.Collected
	for i, f := range rec.Files {
		switch f.Status {
		case StatusAdded:
			out.Counts.Added++
		case StatusModified:
			out.Counts.Modified++
		case StatusDeleted:
			out.Counts.Deleted++
		}
		if f.Held {
			out.Counts.Held++
		}
		if f.Conflict {
			out.Counts.Conflicts++
		}
		if i >= MaxListed {
			out.Truncated = true
			continue
		}
		out.Files = append(out.Files, api.ChangeFile{
			Path: f.Path, Status: f.Status, Size: f.Size, Binary: f.Binary,
			Held: f.Held, HeldWhy: f.HeldWhy, Conflict: f.Conflict,
			Executable: f.Exec, ModeChanged: f.ExecChanged,
		})
	}
	return out, nil
}

// Collected says what a collection found.
type Collected struct {
	// N is the new change set's number, 0 when the guest changed nothing.
	N                                         int
	Added, Modified, Deleted, Held, Conflicts int
	Dropped                                   int
}

// Event is the workspace.changeset event's data.
func (c Collected) Event(reason string) map[string]any {
	return map[string]any{
		"n": c.N, "added": c.Added, "modified": c.Modified, "deleted": c.Deleted,
		"held": c.Held, "conflicts": c.Conflicts, "reason": reason,
	}
}

// Refused is a path of the guest's workspace that was not copied out, and
// the host's reason.
type Refused struct {
	Path, Why string
}

// guestFile is a regular file found in the guest's copied-out workspace.
type guestFile struct {
	full string
	info fs.FileInfo
}

// Collect compares the guest's workspace, copied out to src (a plain tree
// of files and folders, written by the guest), with the baseline, and keeps
// what changed as the new pending change set. It replaces the one before.
// src is consumed: its content moves into the change set and the rest is
// removed.
//
// refused are paths the driver did not copy out although the guest has
// them. They are recorded as dropped, and one that is in the baseline is
// not counted as deleted: the agent did not delete it.
func (w *Workspace) Collect(src, reason string, refused ...Refused) (Collected, error) {
	defer os.RemoveAll(src)
	base, err := ReadBaseline(w.dir)
	if err != nil {
		return Collected{}, err
	}
	st := w.readState()

	// What the guest has, path by path. Its names decide nothing until they
	// pass ValidPath and the rules.
	found := map[string]guestFile{}
	var dropped []string
	droppedCount := 0
	drop := func(p, why string) {
		droppedCount++
		if len(dropped) < maxDroppedListed {
			if len(p) > 200 {
				p = p[:200]
			}
			dropped = append(dropped, strings.ToValidUTF8(p, "?")+": "+why)
		}
	}
	entries := 0
	var walk func(dir, rel string, depth int) error
	walk = func(dir, rel string, depth int) error {
		if depth > maxDepth {
			drop(rel, "folders nested too deep")
			return nil
		}
		list, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, e := range list {
			if entries++; entries > maxCollectEntries {
				return errors.New("the guest's workspace has too many entries to compare")
			}
			p := e.Name()
			if rel != "" {
				p = rel + "/" + e.Name()
			}
			if !ValidPath(p) {
				drop(p, "not a plain relative path")
				continue
			}
			if c, _ := w.classify(p); c == Excluded {
				continue
			}
			full := filepath.Join(dir, e.Name())
			fi, err := os.Lstat(full)
			if err != nil {
				return err
			}
			switch {
			case fi.IsDir():
				if err := walk(full, p, depth+1); err != nil {
					return err
				}
			case fi.Mode().IsRegular():
				found[p] = guestFile{full: full, info: fi}
			default:
				drop(p, "not a regular file or a folder")
			}
		}
		return nil
	}
	if fi, err := os.Lstat(src); err != nil || !fi.IsDir() {
		return Collected{}, errors.New("the guest's workspace was not copied out")
	}
	if err := walk(src, "", 0); err != nil {
		return Collected{}, err
	}
	notTaken := map[string]bool{}
	for _, r := range refused {
		drop(r.Path, r.Why)
		notTaken[r.Path] = true
	}

	// Compare with the baseline. Links in the baseline are not seen in the
	// guest's copy (the driver does not take links out), so a link is never
	// counted as deleted.
	var files []fileRecord
	paths := make([]string, 0, len(found))
	for p := range found {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		g := found[p]
		sum, err := hashFile(g.full, g.info, nil)
		if err != nil {
			return Collected{}, err
		}
		f := fileRecord{Path: p, Size: g.info.Size(), New: sum, Status: StatusAdded, Exec: executable(g.info.Mode())}
		if be, ok := base.Get(p); ok && (be.Type == "file" || be.Type == "link") {
			f.ExecChanged = be.Type == "file" && executable(be.Mode) != f.Exec
			if be.Sig == fileSig(sum) && !f.ExecChanged {
				continue
			}
			f.Status, f.Old = StatusModified, be.Sig
		}
		files = append(files, f)
	}
	for _, be := range base.Entries {
		if be.Type != "file" {
			continue
		}
		if _, ok := found[be.Path]; ok || notTaken[be.Path] {
			continue
		}
		if c, _ := w.classify(be.Path); c == Excluded {
			continue
		}
		files = append(files, fileRecord{Path: be.Path, Status: StatusDeleted, Size: be.Size, Old: be.Sig})
	}

	// What the user discarded stays discarded while the guest keeps it as it
	// was then.
	discarded := map[string]string{}
	kept := files[:0]
	for _, f := range files {
		key := discardKey(f)
		if st.Discarded[f.Path] == key {
			discarded[f.Path] = key
			continue
		}
		kept = append(kept, f)
	}
	files = kept
	st.Discarded = discarded

	if len(files) == 0 {
		if err := w.removeOtherSets(0); err != nil {
			return Collected{}, err
		}
		return Collected{Dropped: droppedCount}, w.writeState(st)
	}

	n := st.LastN + 1
	if rec, _ := w.pending(); rec != nil && rec.N >= n {
		n = rec.N + 1
	}
	building := filepath.Join(w.changesDir(), ".building-"+strconv.Itoa(n))
	if err := os.RemoveAll(building); err != nil {
		return Collected{}, err
	}
	if err := os.MkdirAll(building, 0o700); err != nil {
		return Collected{}, err
	}
	out := Collected{Dropped: droppedCount}
	// A file deleted by this change set, by folded name: an added file whose
	// name differs from it only in case is a rename, not a conflict, on a
	// file system that ignores case.
	deleted := map[string]string{}
	for _, f := range files {
		if f.Status == StatusDeleted {
			deleted[fold(f.Path)] = f.Old
		}
	}
	repos := EmbeddedRepos(paths)
	for i := range files {
		f := &files[i]
		class, why := w.classify(f.Path)
		if class == Ordinary && f.Status != StatusDeleted && InEmbeddedRepo(repos, f.Path) {
			f.Embedded = true
			class, why = Held, embeddedWhy
		}
		switch class {
		case Never:
			f.Held, f.Never, f.HeldWhy = true, true, why
		case Held:
			f.Held, f.HeldWhy = true, why
		}
		if f.Status != StatusDeleted {
			dst := contentPath(building, "new", f.Path)
			if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
				return Collected{}, err
			}
			if err := os.Rename(found[f.Path].full, dst); err != nil {
				return Collected{}, err
			}
			f.Binary = fileLooksBinary(dst)
		}
		w.checkHost(f, base, building, deleted)
		if f.Status == StatusDeleted && f.OldStored {
			f.Binary = fileLooksBinary(contentPath(building, "old", f.Path))
		}
		switch f.Status {
		case StatusAdded:
			out.Added++
		case StatusModified:
			out.Modified++
		case StatusDeleted:
			out.Deleted++
		}
		if f.Held {
			out.Held++
		}
		if f.Conflict {
			out.Conflicts++
		}
	}
	// Ordinary files first; git's own files, which are never applied, last.
	sort.SliceStable(files, func(i, j int) bool {
		if files[i].Never != files[j].Never {
			return !files[i].Never
		}
		return files[i].Path < files[j].Path
	})
	rec := record{V: 1, N: n, Collected: store.FormatTime(w.now()), Reason: reason, Files: files, Dropped: dropped, DroppedCount: droppedCount}
	if err := writeJSON(filepath.Join(building, recordName), rec); err != nil {
		return Collected{}, err
	}
	if err := os.Rename(building, w.setDir(n)); err != nil {
		return Collected{}, err
	}
	if err := w.removeOtherSets(n); err != nil {
		return Collected{}, err
	}
	st.LastN = n
	if err := w.writeState(st); err != nil {
		return Collected{}, err
	}
	out.N = n
	return out, nil
}

// checkHost compares the project folder with the baseline at f's path and
// marks a conflict when the user changed it since. For a modified or deleted
// file it keeps the project's content as it is now, for the diff.
func (w *Workspace) checkHost(f *fileRecord, base *Baseline, set string, deleted map[string]string) {
	e, err := readHost(w.root, f.Path, nil)
	if err != nil {
		f.Conflict, f.ConflictWhy = true, err.Error()
		return
	}
	switch f.Status {
	case StatusAdded:
		be, ok := base.Get(f.Path)
		renamed := e.sig != sigNone && deleted[fold(f.Path)] == e.sig
		if e.sig != sigNone && !renamed && !(e.sig == sigDir && ok && be.Type == "dir") {
			f.Conflict, f.ConflictWhy = true, "the project folder has something at this path that was not there when it was copied in"
		}
	default:
		if e.sig != f.Old {
			f.Conflict, f.ConflictWhy = true, "the file in the project folder changed since it was copied in"
		}
	}
	if f.Status != StatusAdded && e.info != nil && e.info.Mode().IsRegular() && e.size <= MaxFileBytes {
		dst := contentPath(set, "old", f.Path)
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return
		}
		out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
		if err != nil {
			return
		}
		_, err = readHost(w.root, f.Path, out)
		if cerr := out.Close(); err == nil && cerr == nil {
			f.OldStored = true
		} else {
			os.Remove(dst)
		}
	}
}

// fileLooksBinary reads the start of a stored file.
func fileLooksBinary(path string) bool {
	f, err := openNoFollow(path, nil)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 8192)
	n, _ := io.ReadFull(f, buf)
	return looksBinary(buf[:n], n < len(buf))
}

// looksBinary says whether bytes are not text: a NUL byte, or not UTF-8.
// When the bytes are only the start of a file, a character cut at the end
// does not count.
func looksBinary(b []byte, whole bool) bool {
	for _, c := range b {
		if c == 0 {
			return true
		}
	}
	if !whole {
		for i := 0; i < utf8.UTFMax && len(b) > 0 && !utf8.Valid(b); i++ {
			b = b[:len(b)-1]
		}
	}
	return !utf8.Valid(b)
}

// matchesAny reports whether p is one of list or inside a folder in it.
func matchesAny(list []string, p string) bool {
	for _, q := range list {
		if p == q || strings.HasPrefix(p, q+"/") {
			return true
		}
	}
	return false
}

// Applied says what an apply did.
type Applied struct {
	N                        int
	Applied, Held, Conflicts int
	By                       string
}

// Event is the workspace.applied event's data.
func (a Applied) Event() map[string]any {
	return map[string]any{"n": a.N, "applied": a.Applied, "held": a.Held, "conflicts": a.Conflicts, "by": a.By}
}

// Apply writes change set n into the project folder (SPEC 6.3). Held paths
// wait unless released, nothing under .git is ever written, a path the
// project folder changed since the baseline is a conflict and is left as it
// is, and whatever is replaced or deleted is backed up first. only, when
// not empty, limits the apply to those paths (a folder means everything in
// it). by is "user" or "auto".
func (w *Workspace) Apply(n int, release, only []string, by string) (api.ApplyResult, Applied, error) {
	res := api.ApplyResult{Applied: []string{}, Held: []string{}, Conflicts: []string{}}
	for _, p := range append(append([]string{}, release...), only...) {
		if !ValidPath(p) {
			return res, Applied{}, ErrBadPath
		}
	}
	rec, err := w.pending()
	if err != nil {
		return res, Applied{}, err
	}
	if rec == nil || rec.N != n {
		return res, Applied{}, ErrStale
	}
	base, err := ReadBaseline(w.dir)
	if err != nil {
		return res, Applied{}, err
	}
	set := w.setDir(n)

	var deletions, writes []*fileRecord
	for i := range rec.Files {
		f := &rec.Files[i]
		if len(only) > 0 && !matchesAny(only, f.Path) {
			continue
		}
		class, why := w.classify(f.Path)
		if class == Ordinary && f.Embedded {
			class, why = Held, embeddedWhy
		}
		switch {
		case class == Never:
			f.Held, f.Never, f.HeldWhy = true, true, why
			res.Held = append(res.Held, f.Path)
			continue
		case class == Held && !matchesAny(release, f.Path):
			f.Held, f.HeldWhy = true, why
			res.Held = append(res.Held, f.Path)
			continue
		case class == Excluded:
			continue
		}
		if f.Status == StatusDeleted {
			deletions = append(deletions, f)
		} else {
			writes = append(writes, f)
		}
	}
	// Deletions first, deepest first, so that a file that became a folder
	// (or the other way round), or a name whose case changed, can land.
	sort.SliceStable(deletions, func(i, j int) bool {
		return strings.Count(deletions[i].Path, "/") > strings.Count(deletions[j].Path, "/")
	})

	backupDir := ""
	ensureBackup := func() (string, error) {
		if backupDir != "" {
			return backupDir, nil
		}
		dir := filepath.Join(w.dir, BackupsDir, fmt.Sprintf("%d-%s", n, w.now().UTC().Format("20060102T150405.000000000")))
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return "", err
		}
		backupDir = dir
		return dir, nil
	}
	applied := map[string]bool{}
	conflict := func(f *fileRecord, why string) {
		f.Conflict, f.ConflictWhy = true, why
		res.Conflicts = append(res.Conflicts, f.Path)
	}

	for _, f := range deletions {
		e, err := readHost(w.root, f.Path, nil)
		switch {
		case err != nil:
			conflict(f, err.Error())
			continue
		case e.sig == sigNone:
			// Already gone from the project folder: nothing to do.
		case e.sig != f.Old:
			conflict(f, "the file in the project folder changed since it was copied in")
			continue
		default:
			dir, err := ensureBackup()
			if err == nil {
				err = backup(w.root, f.Path, dir, e)
			}
			if err == nil {
				err = removeHost(w.root, f.Path, e)
			}
			if err != nil {
				conflict(f, err.Error())
				continue
			}
		}
		base.set(f.Path, nil)
		applied[f.Path] = true
	}

	sort.SliceStable(writes, func(i, j int) bool { return writes[i].Path < writes[j].Path })
	for _, f := range writes {
		e, err := readHost(w.root, f.Path, nil)
		if err != nil {
			conflict(f, err.Error())
			continue
		}
		// A new file is an ordinary one, or one that can be run. A modified
		// file keeps the mode it has in the project folder, but for that.
		mode := fs.FileMode(0o644)
		if f.Exec {
			mode = 0o755
		}
		switch f.Status {
		case StatusModified:
			if e.sig != f.Old {
				conflict(f, "the file in the project folder changed since it was copied in")
				continue
			}
			if e.info != nil && e.info.Mode().IsRegular() {
				mode = e.info.Mode().Perm()
				switch {
				case f.ExecChanged && f.Exec:
					mode |= (mode & 0o444) >> 2 // whoever may read it may run it
				case f.ExecChanged:
					mode &^= 0o111
				}
			}
		case StatusAdded:
			be, inBase := base.Get(f.Path)
			emptyDir := e.sig == sigDir && inBase && be.Type == "dir" && isEmptyDir(filepath.Join(w.root, filepath.FromSlash(f.Path)))
			if e.sig != sigNone && !emptyDir {
				conflict(f, "the project folder has something at this path that was not there when it was copied in")
				continue
			}
		}
		if e.info != nil && e.sig != sigDir {
			dir, err := ensureBackup()
			if err == nil {
				err = backup(w.root, f.Path, dir, e)
			}
			if err != nil {
				conflict(f, err.Error())
				continue
			}
		}
		if err := writeHost(w.root, f.Path, contentPath(set, "new", f.Path), f.New, mode, e); err != nil {
			conflict(f, err.Error())
			continue
		}
		base.set(f.Path, &Entry{Path: f.Path, Type: "file", Size: f.Size, Mode: mode, Sig: fileSig(f.New)})
		applied[f.Path] = true
	}

	// What was applied leaves the change set; what waits stays in it.
	kept := rec.Files[:0]
	for _, f := range rec.Files {
		if applied[f.Path] {
			res.Applied = append(res.Applied, f.Path)
			os.Remove(contentPath(set, "new", f.Path))
			os.Remove(contentPath(set, "old", f.Path))
			continue
		}
		kept = append(kept, f)
	}
	rec.Files = kept
	sort.Strings(res.Applied)
	if len(applied) > 0 {
		if err := base.Write(w.dir); err != nil {
			return res, Applied{}, err
		}
	}
	st := w.readState()
	st.Applied += len(applied)
	if len(rec.Files) == 0 {
		if err := os.RemoveAll(set); err != nil {
			return res, Applied{}, err
		}
	} else if err := writeJSON(filepath.Join(set, recordName), rec); err != nil {
		return res, Applied{}, err
	}
	if err := w.writeState(st); err != nil {
		return res, Applied{}, err
	}
	if backupDir != "" {
		res.Backup = backupDir
	}
	return res, Applied{N: n, Applied: len(res.Applied), Held: len(res.Held), Conflicts: len(res.Conflicts), By: by}, nil
}

func isEmptyDir(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	names, err := f.Readdirnames(1)
	return len(names) == 0 && errors.Is(err, io.EOF)
}

// Discard drops change set n. What it held is remembered, so that the next
// collection does not offer it again unless the guest changes it further.
func (w *Workspace) Discard(n int) error {
	rec, err := w.pending()
	if err != nil {
		return err
	}
	if rec == nil || rec.N != n {
		return ErrStale
	}
	st := w.readState()
	for _, f := range rec.Files {
		st.Discarded[f.Path] = discardKey(f)
	}
	if err := os.RemoveAll(w.setDir(n)); err != nil {
		return err
	}
	return w.writeState(st)
}

// find returns the record of one path in change set n.
func (w *Workspace) find(n int, p string) (*record, *fileRecord, error) {
	rec, err := w.pending()
	if err != nil {
		return nil, nil, err
	}
	if rec == nil || rec.N != n {
		return nil, nil, ErrStale
	}
	for i := range rec.Files {
		if rec.Files[i].Path == p {
			return rec, &rec.Files[i], nil
		}
	}
	return nil, nil, ErrNoSuchPath
}

// readStored reads up to max bytes of a stored side of a file, and whether
// there was more.
func readStored(path string, max int64) ([]byte, bool, error) {
	f, err := openNoFollow(path, nil)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, false, err
	}
	if int64(len(b)) > max {
		return b[:max], true, nil
	}
	return b, false, nil
}

// Diff returns one file's old and new text (GET changes/{n}/diff).
func (w *Workspace) Diff(n int, p string) (api.FileDiff, error) {
	_, f, err := w.find(n, p)
	if err != nil {
		return api.FileDiff{}, err
	}
	out := api.FileDiff{Path: f.Path, Status: f.Status, Binary: f.Binary, Executable: f.Exec, ModeChanged: f.ExecChanged}
	if f.Binary {
		return out, nil
	}
	set := w.setDir(n)
	text := func(side string) (*string, error) {
		b, cut, err := readStored(contentPath(set, side, f.Path), MaxText)
		if err != nil {
			return nil, err
		}
		if cut {
			out.Truncated = true
			for i := 0; i < utf8.UTFMax && !utf8.Valid(b); i++ {
				b = b[:len(b)-1]
			}
		}
		s := string(b)
		return &s, nil
	}
	if f.Status != StatusAdded {
		if f.OldStored {
			if out.Old, err = text("old"); err != nil {
				return api.FileDiff{}, err
			}
		} else {
			out.Truncated = true // too large, or not a plain file, to keep
		}
	}
	if f.Status != StatusDeleted {
		if out.New, err = text("new"); err != nil {
			return api.FileDiff{}, err
		}
	}
	return out, nil
}

// File returns the bytes of one side of a file and the type to serve them
// as (GET changes/{n}/file). Only the four image types are named by their
// content; anything else is plain bytes.
func (w *Workspace) File(n int, p, side string) ([]byte, string, error) {
	if side == "" {
		side = "new"
	}
	if side != "new" && side != "old" {
		return nil, "", ErrBadPath
	}
	_, f, err := w.find(n, p)
	if err != nil {
		return nil, "", err
	}
	if (side == "new" && f.Status == StatusDeleted) || (side == "old" && (f.Status == StatusAdded || !f.OldStored)) {
		return nil, "", ErrNoContent
	}
	b, cut, err := readStored(contentPath(w.setDir(n), side, f.Path), MaxFileBytes)
	if err != nil {
		return nil, "", err
	}
	if cut {
		return nil, "", ErrTooLarge
	}
	return b, imageType(b), nil
}

// imageType names PNG, JPEG, GIF and WebP by their first bytes.
func imageType(b []byte) string {
	switch {
	case len(b) >= 8 && string(b[:8]) == "\x89PNG\r\n\x1a\n":
		return "image/png"
	case len(b) >= 3 && b[0] == 0xFF && b[1] == 0xD8 && b[2] == 0xFF:
		return "image/jpeg"
	case len(b) >= 6 && (string(b[:6]) == "GIF87a" || string(b[:6]) == "GIF89a"):
		return "image/gif"
	case len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return "image/webp"
	}
	return "application/octet-stream"
}

// FreeBytes is the space left on the file system that holds path.
func FreeBytes(path string) (uint64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, err
	}
	return uint64(st.Bavail) * uint64(st.Bsize), nil
}

// APIError turns an error of this package into the API's answer.
func APIError(err error) *api.Error {
	switch {
	case errors.Is(err, ErrStale):
		return &api.Error{Status: 409, Code: api.CodeStaleChangeSet, Message: err.Error()}
	case errors.Is(err, ErrNoSuchPath), errors.Is(err, ErrNoContent):
		return &api.Error{Status: 404, Code: api.CodeNotFound, Message: err.Error()}
	case errors.Is(err, ErrBadPath):
		return &api.Error{Status: 400, Code: api.CodeBadRequest, Message: err.Error()}
	case errors.Is(err, ErrTooLarge):
		return &api.Error{Status: 413, Code: api.CodeChangeTooLarge, Message: err.Error() + fmt.Sprintf(" (at most %d MiB)", MaxFileBytes>>20)}
	case errors.Is(err, ErrNoBaseline):
		return &api.Error{Status: 409, Code: api.CodeNoBaseline, Message: err.Error()}
	}
	return &api.Error{Status: 500, Code: api.CodeInternal, Message: err.Error()}
}
