package guest

import (
	"encoding/json"
	"errors"
	"io"
	"sync"
)

// Messages the host sends to the guest, protocol version 0. Like the rest of
// this protocol they stand in for what the adapters will send.
type (
	// Start asks the program in the guest to launch the agent.
	Start struct {
		Type    string            `json:"type"` // "start"
		Adapter string            `json:"adapter"`
		Env     map[string]string `json:"env"`
	}
	// Message is one message for the agent, with the images the user
	// attached to it.
	Message struct {
		Type   string  `json:"type"` // "message"
		Text   string  `json:"text"`
		Images []Image `json:"images,omitempty"`
	}
	// Stop asks the agent to finish.
	Stop struct {
		Type string `json:"type"` // "stop"
	}
)

// Messages of the agent channel (docs/API.md): what the user can ask of the
// agent beyond a message. All of them are made by the host.
type (
	// Image is a picture attached to a message. Data is base64.
	Image struct {
		Mime string `json:"mime"`
		Data string `json:"data"`
	}
	// Abort ends the agent's turn where it is.
	Abort struct {
		Type string `json:"type"` // "abort"
	}
	// Thinking sets the agent's thinking level.
	Thinking struct {
		Type  string `json:"type"` // "thinking"
		Level string `json:"level"`
	}
	// Answer answers one of the agent's questions. ID is the guest's own
	// identifier of the question, handed back as it came.
	Answer struct {
		Type    string `json:"type"` // "answer"
		ID      string `json:"id"`
		Approve bool   `json:"approve"`
	}
	// Compact asks the agent to compact its context now. Keep says what the
	// summary must keep.
	Compact struct {
		Type string `json:"type"` // "compact"
		Keep string `json:"keep,omitempty"`
	}
	// AutoCompaction turns the agent's automatic compaction on or off.
	AutoCompaction struct {
		Type    string `json:"type"` // "auto_compaction"
		Enabled bool   `json:"enabled"`
	}
	// Tell gives the agent a note about its sandbox (SPEC 9.1). Text is the
	// note as the host recorded it; Settings are the sandbox's settings as
	// they are now, for an adapter that words the note itself.
	Tell struct {
		Type     string   `json:"type"` // "tell"
		Text     string   `json:"text"`
		Settings Settings `json:"settings"`
	}
)

// Settings are a sandbox's settings as the host knows them, for telling the
// agent where it runs. None of it comes from the guest.
type Settings struct {
	// Network is sealed, gated or open; Allow and Registries are what gated
	// lets through.
	Network    string   `json:"network"`
	Allow      []string `json:"allow,omitempty"`
	Registries bool     `json:"registries,omitempty"`
	// Approvals is auto or ask.
	Approvals string `json:"approvals"`
	// Workspace is snapshot or mount, and Folder the name of the user's
	// folder (its last element only), empty when there is none.
	Workspace string `json:"workspace,omitempty"`
	Folder    string `json:"folder,omitempty"`
	// Model is the model's identifier at its provider.
	Model          string `json:"model,omitempty"`
	AutoCompaction *bool  `json:"auto_compaction,omitempty"`
	// Until is the agent's deadline in RFC 3339, empty when it has none.
	Until string `json:"until,omitempty"`
	// Place is "host" for an agent that runs on this computer itself (SPEC
	// 14.1), and empty in a guest. Path is then the folder it works in, by
	// its absolute path, which is the agent's own working folder.
	Place string `json:"place,omitempty"`
	Path  string `json:"path,omitempty"`
}

// ErrNotReading means the guest has not read what was already sent, and the
// queue for it is full.
var ErrNotReading = errors.New("the guest is not reading; message dropped")

// Writer sends messages to a guest without ever making the caller wait for
// the guest. A guest that never reads its input fills the queue and loses
// further messages; it cannot stall the supervisor.
type Writer struct {
	queue chan []byte
	done  chan struct{}
	once  sync.Once
	dst   io.WriteCloser
}

// NewWriter starts a Writer on dst with room for queue waiting messages.
func NewWriter(dst io.WriteCloser, queue int) *Writer {
	if queue <= 0 {
		queue = DefaultLimits().SendQueue
	}
	w := &Writer{queue: make(chan []byte, queue), done: make(chan struct{}), dst: dst}
	go func() {
		for {
			select {
			case <-w.done:
				return
			case line := <-w.queue:
				if _, err := dst.Write(line); err != nil {
					return
				}
			}
		}
	}()
	return w
}

// Send queues one message. It returns ErrNotReading when the queue is full.
func (w *Writer) Send(msg any) error {
	line, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	line = append(line, '\n')
	select {
	case <-w.done:
		return errors.New("the channel to the guest is closed")
	default:
	}
	select {
	case w.queue <- line:
		return nil
	default:
		return ErrNotReading
	}
}

// Close closes the channel to the guest. A write that is waiting on the
// guest is abandoned.
func (w *Writer) Close() {
	w.once.Do(func() {
		close(w.done)
		w.dst.Close()
	})
}
