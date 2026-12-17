package workspace

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// What is at a path on the host, as one comparable string: "file:<sha256>",
// "link:<target>", "dir", "other", or "" when nothing is there. A baseline
// entry and the file in the project folder are the same when their
// signatures are equal.
const (
	sigDir   = "dir"
	sigOther = "other"
	sigNone  = ""
)

func fileSig(sum string) string    { return "file:" + sum }
func linkSig(target string) string { return "link:" + target }

// errNotPlain means a folder on the way to a path is not a real folder: a
// link, a file, or something else. Nothing is done through it.
type errNotPlain struct{ at string }

func (e errNotPlain) Error() string {
	return fmt.Sprintf("%s in the project folder is not a plain folder (a link or a file is there); nothing is written through it", e.at)
}

// fileID identifies a folder, so that a check made before a write can be
// made again just before the write lands.
type fileID struct{ dev, ino uint64 }

func idOf(fi fs.FileInfo) fileID {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return fileID{uint64(st.Dev), uint64(st.Ino)}
	}
	return fileID{}
}

// walkParents checks every folder between root and rel's last component,
// one at a time with lstat, so a link is never followed. With create,
// missing folders are made. It returns the parent folder and the identity
// of each folder on the way.
func walkParents(root, rel string, create bool) (string, []fileID, error) {
	fi, err := os.Lstat(root)
	if err != nil {
		return "", nil, fmt.Errorf("the project folder %s: %w", root, err)
	}
	if !fi.IsDir() {
		return "", nil, fmt.Errorf("the project folder %s is not a folder any more", root)
	}
	ids := []fileID{idOf(fi)}
	dir := root
	parts := strings.Split(rel, "/")
	for i, part := range parts[:len(parts)-1] {
		dir = filepath.Join(dir, part)
		fi, err := os.Lstat(dir)
		if errors.Is(err, fs.ErrNotExist) && create {
			if err := os.Mkdir(dir, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
				return "", nil, err
			}
			fi, err = os.Lstat(dir)
		}
		if err != nil {
			return "", nil, err
		}
		if !fi.IsDir() {
			return "", nil, errNotPlain{strings.Join(parts[:i+1], "/")}
		}
		ids = append(ids, idOf(fi))
	}
	return dir, ids, nil
}

// sameParents reports whether the folders walkParents saw are still the
// same folders.
func sameParents(root, rel string, ids []fileID) bool {
	_, now, err := walkParents(root, rel, false)
	if err != nil || len(now) != len(ids) {
		return false
	}
	for i := range ids {
		if now[i] != ids[i] {
			return false
		}
	}
	return true
}

// hostEntry is what is at a path in the project folder.
type hostEntry struct {
	sig  string
	size int64
	mode fs.FileMode
	info fs.FileInfo // nil when nothing is there
}

// readHost looks at root/rel without following any link. When copy is not
// nil, a regular file's content is also written to it (as it is hashed, so
// what was copied is what the signature says).
func readHost(root, rel string, copyTo io.Writer) (hostEntry, error) {
	parent, _, err := walkParents(root, rel, false)
	if errors.Is(err, fs.ErrNotExist) {
		return hostEntry{sig: sigNone}, nil
	}
	if err != nil {
		return hostEntry{}, err
	}
	full := filepath.Join(parent, filepath.Base(filepath.FromSlash(rel)))
	fi, err := os.Lstat(full)
	if errors.Is(err, fs.ErrNotExist) {
		return hostEntry{sig: sigNone}, nil
	}
	if err != nil {
		return hostEntry{}, err
	}
	e := hostEntry{size: fi.Size(), mode: fi.Mode(), info: fi}
	switch {
	case fi.Mode().IsRegular():
		sum, err := hashFile(full, fi, copyTo)
		if err != nil {
			return hostEntry{}, err
		}
		e.sig = fileSig(sum)
	case fi.Mode()&fs.ModeSymlink != 0:
		target, err := os.Readlink(full)
		if err != nil {
			return hostEntry{}, err
		}
		e.sig = linkSig(target)
	case fi.IsDir():
		e.sig = sigDir
	default:
		e.sig = sigOther
	}
	return e, nil
}

// openNoFollow opens a regular file for reading, refusing a link, and
// checks that it is the file lstat saw.
func openNoFollow(path string, want fs.FileInfo) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if !fi.Mode().IsRegular() || (want != nil && !os.SameFile(fi, want)) {
		f.Close()
		return nil, fmt.Errorf("%s changed while it was read", path)
	}
	return f, nil
}

// hashFile returns a regular file's SHA-256, copying its content to w on
// the way when w is not nil.
func hashFile(path string, want fs.FileInfo, w io.Writer) (string, error) {
	f, err := openNoFollow(path, want)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	var dst io.Writer = h
	if w != nil {
		dst = io.MultiWriter(h, w)
	}
	if _, err := io.Copy(dst, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// randomName is a temporary name in the same folder as the file it will
// replace, so that the replacement is one rename.
func randomName() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return ".groundstop-" + hex.EncodeToString(b) + ".tmp"
}

// backup copies what is at root/rel (a file or a link) to dir/rel before it
// is replaced or deleted. A link is copied as a link and never followed.
func backup(root, rel, dir string, e hostEntry) error {
	if e.info == nil || e.sig == sigDir || e.sig == sigOther {
		return nil
	}
	dst := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	src := filepath.Join(root, filepath.FromSlash(rel))
	if strings.HasPrefix(e.sig, "link:") {
		return os.Symlink(strings.TrimPrefix(e.sig, "link:"), dst)
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	sum, err := hashFile(src, e.info, out)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && fileSig(sum) != e.sig {
		err = fmt.Errorf("%s changed while it was backed up", rel)
	}
	return err
}

// errChanged means the project folder changed at a path between the check
// and the write. Nothing was written.
var errChanged = errors.New("the file in the project folder changed just now")

// writeHost puts the content of src (which must hash to sum) at root/rel,
// creating missing folders, never following a link, through a temporary
// file in the same folder and one rename. expect is the signature the
// destination must have when the rename lands, and e what was seen there.
func writeHost(root, rel, src, sum string, mode fs.FileMode, expect hostEntry) error {
	parent, ids, err := walkParents(root, rel, true)
	if err != nil {
		return err
	}
	in, err := openNoFollow(src, nil)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := filepath.Join(parent, randomName())
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, mode)
	if err != nil {
		return err
	}
	done := false
	defer func() {
		if !done {
			os.Remove(tmp)
		}
	}()
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(out, h), in)
	if err == nil {
		err = out.Chmod(mode) // the umask does not decide what the user gets back
	}
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != sum {
		return errors.New("the stored change set does not match its record; collect again")
	}
	// Check again just before the rename: the folders on the way are the
	// ones checked, and the destination is what it was.
	if !sameParents(root, rel, ids) {
		return errChanged
	}
	dest := filepath.Join(parent, filepath.Base(filepath.FromSlash(rel)))
	if !unchanged(dest, expect) {
		return errChanged
	}
	if expect.sig == sigDir {
		// An empty folder that the change replaces by a file.
		if err := os.Remove(dest); err != nil {
			return fmt.Errorf("%s: a folder is in the way and is not empty", rel)
		}
	}
	if err := os.Rename(tmp, dest); err != nil {
		return err
	}
	done = true
	return nil
}

// removeHost deletes the file or link at root/rel, after checking that it
// is still what was seen.
func removeHost(root, rel string, expect hostEntry) error {
	parent, ids, err := walkParents(root, rel, false)
	if err != nil {
		return err
	}
	dest := filepath.Join(parent, filepath.Base(filepath.FromSlash(rel)))
	if !sameParents(root, rel, ids) || !unchanged(dest, expect) {
		return errChanged
	}
	return os.Remove(dest)
}

// unchanged reports whether path is still the entry that was seen: the same
// file, with the same size and time, or still nothing.
func unchanged(path string, e hostEntry) bool {
	fi, err := os.Lstat(path)
	if e.info == nil {
		return errors.Is(err, fs.ErrNotExist)
	}
	if err != nil {
		return false
	}
	return os.SameFile(fi, e.info) && fi.Size() == e.info.Size() && fi.ModTime().Equal(e.info.ModTime()) && fi.Mode() == e.info.Mode()
}
