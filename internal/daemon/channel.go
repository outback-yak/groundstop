package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/guest"
	"github.com/outback-yak/groundstop/internal/supervisor"
)

// The agent channel behind the API: messages for the agent and what else
// the user can ask of it (SPEC 9, docs/API.md).

// channelTimeout bounds a question to a supervisor about its agent. A
// message with images takes longer to hand over than a status.
const channelTimeout = 30 * time.Second

type sandboxRoute = func(w http.ResponseWriter, r *http.Request, id string, rest []string)

// registerChannel adds the channel's routes.
func (d *Daemon) registerChannel() {
	// one makes a route of a single path element that takes one method.
	one := func(m string, h func(w http.ResponseWriter, r *http.Request, id string)) sandboxRoute {
		return func(w http.ResponseWriter, r *http.Request, id string, rest []string) {
			if len(rest) != 0 {
				writeError(w, http.StatusNotFound, api.CodeNotFound, "no such route")
				return
			}
			if method(w, r, m) {
				h(w, r, id)
			}
		}
	}
	d.sandboxRoutes["messages"] = one(http.MethodPost, d.handleMessage)
	d.sandboxRoutes["abort"] = one(http.MethodPost, func(w http.ResponseWriter, r *http.Request, id string) {
		d.channelCall(w, id, http.StatusAccepted, func(c *supervisor.Client) error { return c.Abort() })
	})
	d.sandboxRoutes["thinking"] = one(http.MethodPost, func(w http.ResponseWriter, r *http.Request, id string) {
		var req api.ThinkingRequest
		if decodeBody(w, r, &req, false) {
			d.channelCall(w, id, http.StatusOK, func(c *supervisor.Client) error { return c.SetThinking(req.Level) })
		}
	})
	d.sandboxRoutes["approval-mode"] = one(http.MethodPost, func(w http.ResponseWriter, r *http.Request, id string) {
		var req api.ApprovalModeRequest
		if decodeBody(w, r, &req, false) {
			d.channelCall(w, id, http.StatusOK, func(c *supervisor.Client) error { return c.SetApprovalMode(req.Mode) })
		}
	})
	d.sandboxRoutes["approvals"] = func(w http.ResponseWriter, r *http.Request, id string, rest []string) {
		if len(rest) != 1 || rest[0] == "" {
			writeError(w, http.StatusNotFound, api.CodeNotFound, "no such route; answer a question with POST approvals/{id}")
			return
		}
		if !method(w, r, http.MethodPost) {
			return
		}
		var req api.AnswerRequest
		if !decodeBody(w, r, &req, false) {
			return
		}
		if req.Approve == nil {
			writeError(w, http.StatusBadRequest, api.CodeBadRequest, "an answer needs approve: true or false")
			return
		}
		d.channelCall(w, id, http.StatusOK, func(c *supervisor.Client) error { return c.Answer(rest[0], *req.Approve) })
	}
	d.sandboxRoutes["compact"] = one(http.MethodPost, func(w http.ResponseWriter, r *http.Request, id string) {
		var req api.CompactRequest
		if decodeBody(w, r, &req, true) {
			d.channelCall(w, id, http.StatusAccepted, func(c *supervisor.Client) error { return c.Compact(req.Keep) })
		}
	})
	d.sandboxRoutes["auto-compaction"] = one(http.MethodPost, func(w http.ResponseWriter, r *http.Request, id string) {
		var req api.AutoCompactionRequest
		if !decodeBody(w, r, &req, false) {
			return
		}
		if req.Enabled == nil {
			writeError(w, http.StatusBadRequest, api.CodeBadRequest, "enabled must be true or false")
			return
		}
		d.channelCall(w, id, http.StatusOK, func(c *supervisor.Client) error { return c.SetAutoCompaction(*req.Enabled) })
	})
	d.sandboxRoutes["live"] = one(http.MethodGet, d.handleLive)
}

// channelCall asks a sandbox's supervisor for one thing and answers with
// the sandbox as it is afterwards.
func (d *Daemon) channelCall(w http.ResponseWriter, id string, okStatus int, call func(*supervisor.Client) error) {
	err := call(supervisor.NewClient(d.layout.Sandbox(id), channelTimeout))
	var reqErr *supervisor.RequestError
	switch {
	case errors.Is(err, supervisor.ErrNoSupervisor), errors.Is(err, supervisor.ErrNotRunning):
		writeError(w, http.StatusConflict, api.CodeSandboxStopped, "the sandbox is not running; start it with: groundstop sandbox start "+id)
	case errors.Is(err, supervisor.ErrNoSuchQuestion):
		writeError(w, http.StatusNotFound, api.CodeNotFound, "no question of the agent waits with that identifier; see: groundstop sandbox approvals "+id)
	case errors.As(err, &reqErr) && reqErr.TooLarge:
		writeError(w, http.StatusRequestEntityTooLarge, api.CodeTooLarge, reqErr.Message)
	case errors.As(err, &reqErr):
		writeError(w, http.StatusBadRequest, api.CodeBadRequest, reqErr.Message)
	case err != nil:
		writeError(w, http.StatusInternalServerError, api.CodeInternal, err.Error())
	default:
		sb, _ := d.inspect(id, false)
		writeJSON(w, okStatus, sb)
	}
}

// handleMessage hands the agent of a sandbox one message from the user:
// POST /v1/sandboxes/{id}/messages. It answers once the supervisor has the
// message; what the agent does with it is in the event log.
func (d *Daemon) handleMessage(w http.ResponseWriter, r *http.Request, id string) {
	var req api.ChannelMessageRequest
	dec := jsonDecoder(r.Body)
	if err := dec.Decode(&req); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, api.CodeTooLarge, "the message is larger than the daemon takes")
			return
		}
		writeError(w, http.StatusBadRequest, api.CodeBadRequest, "the request body is not valid: "+err.Error())
		return
	}
	if strings.TrimSpace(req.Text) == "" || !utf8.ValidString(req.Text) {
		writeError(w, http.StatusBadRequest, api.CodeBadRequest, "a message needs text")
		return
	}
	if strings.HasPrefix(strings.TrimSpace(req.Text), supervisor.ReservedPrefix) {
		writeError(w, http.StatusBadRequest, api.CodeBadRequest, "a message may not start with "+supervisor.ReservedPrefix+": those commands are Groundstop's own")
		return
	}
	images := make([]guest.Image, 0, len(req.Images))
	for _, im := range req.Images {
		images = append(images, guest.Image{Mime: im.Mime, Data: im.Data})
	}
	if err := guest.CheckImages(images); err != nil {
		if errors.Is(err, guest.ErrImageTooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, api.CodeTooLarge, err.Error())
		} else {
			writeError(w, http.StatusBadRequest, api.CodeBadRequest, err.Error())
		}
		return
	}
	d.channelCall(w, id, http.StatusAccepted, func(c *supervisor.Client) error {
		if err := c.SendMessage(req.Text, images); err != nil {
			return err
		}
		// A sandbox started without a task takes its name from the first
		// message (SPEC 8.1); the answer then shows the new name.
		d.nameFromMessage(id, req.Text)
		return nil
	})
}

// handleLive passes on the supervisor's stream of what the agent is
// writing: GET /v1/sandboxes/{id}/live. It is not part of the event log.
func (d *Daemon) handleLive(w http.ResponseWriter, r *http.Request, id string) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, api.CodeInternal, "streaming is not supported on this connection")
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	body, err := supervisor.NewClient(d.layout.Sandbox(id), controlTimeout).Live(ctx)
	if errors.Is(err, supervisor.ErrNoSupervisor) {
		writeError(w, http.StatusConflict, api.CodeSandboxStopped, "the sandbox is not running; start it with: groundstop sandbox start "+id)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, api.CodeInternal, err.Error())
		return
	}
	defer body.Close()
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()
	buf := make([]byte, 32<<10)
	for {
		n, err := body.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			flusher.Flush()
		}
		if err != nil {
			if err != io.EOF && ctx.Err() == nil {
				d.log.Info("live stream ended", "sandbox", id, "error", err.Error())
			}
			return
		}
	}
}

// jsonDecoder reads a request body strictly, as decodeBody does, and leaves
// the error to the caller.
func jsonDecoder(r io.Reader) *json.Decoder {
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	return dec
}
