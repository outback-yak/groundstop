package eval

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/client"
	"github.com/outback-yak/groundstop/internal/provider"
)

// captureTimeout bounds a capture: a sandbox's start and pi's first request.
const captureTimeout = 3 * time.Minute

// CaptureRequest records the first request the guest's pi sends to its
// model, as Groundstop's gateway passes it on: pi's system prompt, its tool
// declarations and its parameters. The tool-call check replays it.
//
// It adds a provider of its own to the daemon, a copy of the provider named
// (or the one local provider) whose address is a recorder on this computer,
// starts a sandbox on an empty folder with that provider, and removes both
// when it has the request.
func CaptureRequest(ctx context.Context, cl *client.Client, providerName string) (map[string]any, error) {
	ctx, cancel := context.WithTimeout(ctx, captureTimeout)
	defer cancel()
	target, err := ModelProvider(ctx, cl, providerName)
	if err != nil && target.Name == "" {
		return nil, err
	}

	got := make(chan []byte, 1)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	srv := &http.Server{Handler: recorder(target.Model, got), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	suffix := make([]byte, 3)
	if _, err := rand.Read(suffix); err != nil {
		return nil, err
	}
	name := "eval-capture-" + hex.EncodeToString(suffix)
	if _, err := cl.AddProvider(ctx, provider.Provider{
		Name: name, Kind: provider.KindOpenAIChat, BaseURL: "http://" + ln.Addr().String(),
		Model: target.Model, ExtraFields: target.ExtraFields,
	}); err != nil {
		return nil, fmt.Errorf("add a provider for the capture: %s", client.Describe(err))
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		_ = cl.RemoveProvider(cleanup, name)
	}()

	project, err := os.MkdirTemp("", "groundstop-capture-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(project)
	spec, _ := json.Marshal(map[string]any{"spec": 1, "name": "eval request capture", "model": map[string]any{"provider": name}})
	task := "hello"
	sb, err := cl.Create(ctx, api.CreateRequest{Spec: spec, BaseDir: project, Task: &task, Thinking: "off"})
	if err != nil {
		return nil, fmt.Errorf("start a sandbox for the capture: %s", client.Describe(err))
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		_, _ = cl.Stop(cleanup, sb.ID)
		_ = cl.Remove(cleanup, sb.ID)
	}()

	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case body := <-got:
			var req map[string]any
			if err := json.Unmarshal(body, &req); err != nil {
				return nil, fmt.Errorf("the captured request is not JSON: %w", err)
			}
			return req, nil
		case <-tick.C:
			now, err := cl.Get(ctx, sb.ID)
			if err == nil && (now.State == "failed" || now.State == "stopped") {
				return nil, fmt.Errorf("the capture's sandbox %s: %s", now.State, now.Error)
			}
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return nil, fmt.Errorf("pi sent no request within %s", captureTimeout)
			}
			return nil, ctx.Err()
		}
	}
}

// recorder stands in for a model server: it lists model, keeps the first
// chat request it gets, and answers every one with a short reply.
func recorder(model string, got chan<- []byte) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/models", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": []any{map[string]any{"id": model, "object": "model"}}})
	})
	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(io.LimitReader(r.Body, 64<<20))
		if err != nil || r.Method != http.MethodPost {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		select {
		case got <- body:
		default:
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, chunk := range []string{
			`{"id":"c","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant","content":"ok"},"finish_reason":null}]}`,
			`{"id":"c","object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
		} {
			fmt.Fprintf(w, "data: %s\n\n", chunk)
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	})
	return mux
}
