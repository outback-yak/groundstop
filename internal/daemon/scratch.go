package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/outback-yak/groundstop/internal/statedir"
)

// Scratch folders: the project folder of a sandbox started without one
// (CreateRequest.Scratch). Each is made empty, in the state directory, and
// named after the first words of the task, so the sandbox gets a name a
// person can tell apart. The folder stays when its sandbox is removed, since
// the agent's work may have been applied into it; it is then a leftover that
// "groundstop doctor --clean" and the web app's settings offer to remove.

// makeScratch makes a new, empty scratch folder and returns its path.
func (d *Daemon) makeScratch(task *string) (string, error) {
	if err := os.MkdirAll(d.layout.Scratch(), 0o700); err != nil {
		return "", err
	}
	name := "scratch"
	if task != nil {
		if words := scratchWords(*task); words != "" {
			name = words
		}
	}
	for {
		id, err := statedir.NewID()
		if err != nil {
			return "", err
		}
		dir := filepath.Join(d.layout.Scratch(), name+"-"+id[:6])
		err = os.Mkdir(dir, 0o700)
		if os.IsExist(err) {
			continue
		}
		return dir, err
	}
}

// dropScratch removes a scratch folder made for a sandbox that was then
// not created. It is still empty, and nothing else knows of it.
func (d *Daemon) dropScratch(dir string) {
	if dir != "" && filepath.Dir(dir) == d.layout.Scratch() {
		_ = os.Remove(dir)
	}
}

// scratchWords makes a folder name of the first words of a task: lower
// case letters and digits joined by "-", at most about 32 bytes.
func scratchWords(task string) string {
	var words []string
	length := 0
	for _, field := range strings.FieldsFunc(strings.ToLower(task), func(r rune) bool {
		return !(r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r)))
	}) {
		if length+len(field) > 32 && len(words) > 0 {
			break
		}
		if len(field) > 32 {
			field = field[:32]
		}
		words = append(words, field)
		length += len(field) + 1
	}
	return strings.Join(words, "-")
}
