package daemon

import (
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/hostinfo"
	"github.com/outback-yak/groundstop/internal/modelrunner"
	"github.com/outback-yak/groundstop/internal/provider"
)

// Model downloads (docs/API.md). The download is a process of its own,
// started and stopped by package modelrunner. How far it is comes from the
// model's files on disk, so the answer is right whichever daemon started it.

// spareBytes is the free space a download must leave on its disk, for the
// system and for the downloader's own files.
const spareBytes = 2 << 30

func (d *Daemon) handleDownload(w http.ResponseWriter, r *http.Request, p provider.Provider, list []provider.Provider) {
	var req api.DownloadRequest
	if !decodeBody(w, r, &req, true) {
		return
	}
	if req.HFToken != "" && !tokenShape(req.HFToken) {
		writeError(w, http.StatusBadRequest, api.CodeBadRequest, "hf_token is not a token: at most 512 printable characters without spaces")
		return
	}
	if !p.Downloadable() {
		writeError(w, http.StatusConflict, api.CodeNotDownloadable, "the provider "+p.Name+" has no download command; add download = [\"/path/to/program\", \"argument\"] to its table in "+d.layout.ConfigFile())
		return
	}
	dl := d.downloadState(p)
	if dl.State != api.DownloadRunning && p.DownloadBytes > 0 {
		// A download that fills the disk would take the sandboxes and the
		// system with it.
		remaining := p.DownloadBytes - dl.BytesDone
		if disk, err := hostinfo.DiskOf(existingParent(p.Files[0])); err == nil && remaining > 0 && remaining+spareBytes > disk.FreeBytes {
			writeError(w, http.StatusConflict, api.CodeNotEnoughSpace, fmt.Sprintf(
				"not enough disk space: %s still to download and %s free, and %s must stay free; make room and try again",
				gigabytes(remaining), gigabytes(disk.FreeBytes), gigabytes(spareBytes)))
			return
		}
	}
	job := modelrunner.Download{Name: p.Name, Command: p.Download}
	if req.HFToken != "" {
		// For this download only: in its environment, not in a file, the
		// service's definition or the log.
		job.Env = []string{"HF_TOKEN=" + req.HFToken}
	}
	run, err := d.models.StartDownload(job)
	if err != nil {
		writeError(w, http.StatusInternalServerError, api.CodeInternal, err.Error())
		return
	}
	if run.Running && dl.State != api.DownloadRunning {
		d.log.Info("model download started", "provider", p.Name, "pid", run.PID)
	}
	writeJSON(w, http.StatusOK, d.describe(r.Context(), p, list, false))
}

func (d *Daemon) handleDownloadCancel(w http.ResponseWriter, r *http.Request, p provider.Provider, list []provider.Provider) {
	stopped, err := d.models.CancelDownload(p.Name)
	if err != nil {
		writeError(w, http.StatusInternalServerError, api.CodeInternal, err.Error())
		return
	}
	if stopped {
		d.log.Info("model download cancelled", "provider", p.Name)
	}
	writeJSON(w, http.StatusOK, d.describe(r.Context(), p, list, false))
}

// downloadState measures a model's files and says where their download is.
func (d *Daemon) downloadState(p provider.Provider) *api.Download {
	done, complete := modelrunner.OnDisk(p.Files)
	// A file a plain downloader is still appending to looks complete. When
	// the size is configured it decides, taken as approximate: a size the
	// user rounded must not keep a model from counting as installed.
	if p.DownloadBytes > 0 && done < p.DownloadBytes/100*95 {
		complete = false
	}
	run := d.models.DownloadStatus(p.Name)
	out := &api.Download{State: api.DownloadIdle, BytesDone: done, BytesTotal: p.DownloadBytes}
	switch {
	case run.Running:
		out.State = api.DownloadRunning
	case run.Exit != nil && *run.Exit != 0:
		out.State = api.DownloadFailed
		out.Error = fmt.Sprintf("the download stopped with code %d", *run.Exit)
		if tail := d.models.DownloadTail(p.Name, 3); tail != "" {
			out.Error += "; its output ends with: " + clip(tail, 400)
		}
		out.Error += ". Starting it again resumes where it stopped."
	case run.Exit != nil && !complete:
		out.State = api.DownloadFailed
		out.Error = "the download finished, but these files are not all there: " + strings.Join(missing(p.Files), ", ")
	case complete:
		out.State = api.DownloadDone
	}
	if out.BytesTotal == 0 && complete {
		out.BytesTotal = done
	}
	if out.BytesTotal > 0 && out.BytesDone > out.BytesTotal {
		out.BytesDone = out.BytesTotal
	}
	if out.State == api.DownloadRunning {
		out.BytesPerSecond = rates.observe(d.models.Dir+"/"+p.Name, run.Started, out.BytesDone)
		if out.BytesPerSecond != nil && *out.BytesPerSecond > 0 && out.BytesTotal > out.BytesDone {
			eta := int64(math.Round(float64(out.BytesTotal-out.BytesDone) / *out.BytesPerSecond))
			out.ETASeconds = &eta
		}
	} else {
		rates.forget(d.models.Dir + "/" + p.Name)
	}
	return out
}

func missing(files []string) []string {
	var out []string
	for _, f := range files {
		if fi, err := os.Stat(f); err != nil || !fi.Mode().IsRegular() {
			out = append(out, f)
		}
	}
	if len(out) == 0 {
		return []string{"(some are still marked as incomplete)"}
	}
	return out
}

// existingParent is the nearest folder of path that exists, for asking how
// much space its disk has before the file is there.
func existingParent(path string) string {
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
			return dir
		}
		if dir == filepath.Dir(dir) {
			return dir
		}
	}
}

func gigabytes(n int64) string { return fmt.Sprintf("%.1f GB", float64(n)/1e9) }

// rateWindow is how far back a download's speed looks.
const rateWindow = 20 * time.Second

// rates remembers how many bytes each running download had at the moments
// it was looked at, to tell its speed. It is the one thing about downloads
// the daemon keeps in memory. It cannot go stale unnoticed: samples older
// than the window are dropped, and a new run (another start time) starts
// afresh.
var rates = &rateBook{runs: map[string]*rateRun{}}

type rateBook struct {
	mu   sync.Mutex
	runs map[string]*rateRun
}

type rateRun struct {
	started string
	samples []rateSample
}

type rateSample struct {
	t     time.Time
	bytes int64
}

// observe records a sample and returns the speed over the window, in bytes
// per second, once there are samples at least a second apart.
func (b *rateBook) observe(key, started string, bytes int64) *float64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	run := b.runs[key]
	if run == nil || run.started != started {
		run = &rateRun{started: started}
		b.runs[key] = run
	}
	kept := run.samples[:0]
	for _, s := range run.samples {
		if now.Sub(s.t) <= rateWindow && s.bytes <= bytes {
			kept = append(kept, s)
		}
	}
	run.samples = append(kept, rateSample{t: now, bytes: bytes})
	first := run.samples[0]
	span := now.Sub(first.t).Seconds()
	if span < 1 {
		return nil
	}
	v := math.Round(float64(bytes-first.bytes) / span)
	return &v
}

func (b *rateBook) forget(key string) {
	b.mu.Lock()
	delete(b.runs, key)
	b.mu.Unlock()
}

// tokenShape reports whether s can be a token: short, printable, and free
// of anything that would end a line or a word.
func tokenShape(s string) bool {
	if len(s) == 0 || len(s) > 512 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] <= ' ' || s[i] > '~' {
			return false
		}
	}
	return true
}
