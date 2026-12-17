package modelrunner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A download runs on its own, records how it ended, and a cancel keeps what
// it wrote.
func TestDownload(t *testing.T) {
	t.Parallel()
	r := &Runner{Dir: t.TempDir()}
	out := filepath.Join(t.TempDir(), "model.gguf")
	t.Cleanup(func() { r.CancelDownload("slow") })

	// A download that never finishes by itself: it appends slowly.
	slow := Download{Name: "slow", Command: []string{"/bin/sh", "-c", `echo fetching; while :; do printf 0123456789 >> "$1"; sleep 0.05; done`, "sh", out}}
	run, err := r.StartDownload(slow)
	if err != nil || !run.Running || run.PID <= 1 {
		t.Fatalf("start: %+v, %v", run, err)
	}
	if again, err := r.StartDownload(slow); err != nil || again.PID != run.PID {
		t.Fatalf("a second start: %+v, %v", again, err)
	}
	if !r.Busy("slow") {
		t.Error("Busy is false while a download runs")
	}
	eventually(t, "bytes on disk", func() bool { n, _ := OnDisk([]string{out}); return n > 0 })
	if ok, err := r.CancelDownload("slow"); !ok || err != nil {
		t.Fatalf("cancel: %v %v", ok, err)
	}
	after := r.DownloadStatus("slow")
	if after.Running || after.Exit != nil {
		t.Errorf("after the cancel: %+v", after)
	}
	if n, complete := OnDisk([]string{out}); n == 0 || !complete {
		t.Errorf("the cancel lost what was downloaded: %d %v", n, complete)
	}
	if !strings.Contains(r.DownloadTail("slow", 3), "fetching") {
		t.Errorf("the output was not kept: %q", r.DownloadTail("slow", 3))
	}

	// One that ends by itself, well and badly.
	for code, cmd := range map[int]string{0: "echo done", 7: "echo 'no space left' >&2; exit 7"} {
		r.StartDownload(Download{Name: "quick", Command: []string{"/bin/sh", "-c", cmd}})
		eventually(t, "the download to end", func() bool { return !r.DownloadStatus("quick").Running })
		if st := r.DownloadStatus("quick"); st.Exit == nil || *st.Exit != code {
			t.Errorf("exit %d recorded as %+v", code, st)
		}
	}
}

func TestOnDisk(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.gguf"), filepath.Join(dir, "b.gguf")
	if n, complete := OnDisk([]string{a, b}); n != 0 || complete {
		t.Errorf("nothing there: %d %v", n, complete)
	}
	os.WriteFile(a, make([]byte, 8192), 0o600)
	os.WriteFile(b+".part", make([]byte, 4096), 0o600)
	if n, complete := OnDisk([]string{a, b}); n != 12288 || complete {
		t.Errorf("one file and a partial one: %d %v", n, complete)
	}
	os.Rename(b+".part", b)
	os.WriteFile(b+".aria2", []byte("x"), 0o600)
	if _, complete := OnDisk([]string{a, b}); complete {
		t.Error("a file aria2 still writes counted as complete")
	}
	os.Remove(b + ".aria2")
	if n, complete := OnDisk([]string{a, b}); n != 12288 || !complete {
		t.Errorf("both there: %d %v", n, complete)
	}
	// A sparse file counts what it holds, not its apparent size.
	sparse := filepath.Join(dir, "sparse")
	f, _ := os.Create(sparse)
	f.Truncate(1 << 30)
	f.Close()
	if n, _ := OnDisk([]string{sparse}); n >= 1<<20 {
		t.Errorf("a sparse file of 1 GiB counted as %d bytes", n)
	}
}

func TestParseMetrics(t *testing.T) {
	text := `# HELP llamacpp:prompt_tokens_total Number of prompt tokens processed.
# TYPE llamacpp:prompt_tokens_total counter
llamacpp:prompt_tokens_total 1200
llamacpp:prompt_seconds_total 2
llamacpp:tokens_predicted_total 300
llamacpp:tokens_predicted_seconds_total 4
llamacpp:prompt_tokens_cached_total 800
llamacpp:predicted_tokens_seconds 77.77
llamacpp:requests_processing 1
llamacpp:requests_deferred 0
go_goroutines 12
`
	m := ParseMetrics(strings.NewReader(text))
	if m == nil || m.TokensGenerated != 300 || m.TokensPrompt != 1200 || m.TokensCached != 800 {
		t.Fatalf("parsed %+v", m)
	}
	if *m.TokensPerSecond != 77.8 || *m.PromptTokensPerSecond != 600 || *m.RequestsProcessing != 1 || *m.RequestsDeferred != 0 {
		t.Errorf("speeds and requests: %v %v %v %v", *m.TokensPerSecond, *m.PromptTokensPerSecond, *m.RequestsProcessing, *m.RequestsDeferred)
	}
	if ParseMetrics(strings.NewReader("go_goroutines 12\n")) != nil {
		t.Error("metrics of another program were taken for llama.cpp's")
	}
}
