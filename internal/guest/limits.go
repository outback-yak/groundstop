// Package guest reads what a guest sends over the supervisor's control
// channel and treats every byte of it as hostile (SPEC section 9, threat
// model boundary B5 and invariants I8 and I11).
//
// The wire format here is a small line-delimited JSON protocol, version 0.
// An adapter translates its agent's own format into it: package piadapter
// does so for pi, and adapters for ACP and plain commands are to come. What
// will not change is the treatment: bounded reads, a schema check, and no
// guest message able to raise an error outside its own handler.
package guest

// Limits bound what a supervisor reads from one guest.
type Limits struct {
	// MaxLineBytes is the longest line accepted, newline included. A longer
	// line is skipped up to its newline without being stored.
	MaxLineBytes int `json:"max_line_bytes"`
	// MaxTextBytes is the longest text field kept from one message. Longer
	// text is cut and marked as truncated.
	MaxTextBytes int `json:"max_text_bytes"`
	// MaxNameBytes is the longest identifier or name kept from one message.
	MaxNameBytes int `json:"max_name_bytes"`
	// EventsPerSecond and Burst bound how many lines are looked at. Above
	// the rate the supervisor stops reading for a moment, which makes the
	// guest wait. No line is dropped for it.
	EventsPerSecond int `json:"events_per_second"`
	Burst           int `json:"burst"`
	// BytesPerSecond bounds how fast the supervisor reads at all. Above it
	// the supervisor stops reading for a moment, which makes the guest wait.
	BytesPerSecond int `json:"bytes_per_second"`
	// ReportMillis is the shortest time between two limit.hit events for the
	// same bound. Hits in between are counted and reported together.
	ReportMillis int `json:"report_millis"`
	// SendQueue is how many messages for the guest may wait when the guest
	// is not reading.
	SendQueue int `json:"send_queue"`
}

// DefaultLimits returns the limits used when host configuration sets none.
func DefaultLimits() Limits {
	return Limits{
		MaxLineBytes:    64 << 10,
		MaxTextBytes:    16 << 10,
		MaxNameBytes:    256,
		EventsPerSecond: 100,
		Burst:           200,
		BytesPerSecond:  4 << 20,
		ReportMillis:    1000,
		SendQueue:       64,
	}
}

// withDefaults replaces every unset or senseless value with its default, so
// a damaged record on disk cannot switch a bound off.
func (l Limits) withDefaults() Limits {
	d := DefaultLimits()
	if l.MaxLineBytes < 64 {
		l.MaxLineBytes = d.MaxLineBytes
	}
	if l.MaxTextBytes <= 0 {
		l.MaxTextBytes = d.MaxTextBytes
	}
	if l.MaxNameBytes <= 0 {
		l.MaxNameBytes = d.MaxNameBytes
	}
	if l.EventsPerSecond <= 0 {
		l.EventsPerSecond = d.EventsPerSecond
	}
	if l.Burst <= 0 {
		l.Burst = l.EventsPerSecond
	}
	if l.BytesPerSecond <= 0 {
		l.BytesPerSecond = d.BytesPerSecond
	}
	if l.ReportMillis <= 0 {
		l.ReportMillis = d.ReportMillis
	}
	if l.SendQueue <= 0 {
		l.SendQueue = d.SendQueue
	}
	return l
}

// Normalized returns l with every unset value replaced by its default.
func (l Limits) Normalized() Limits { return l.withDefaults() }

// Names of the bounds reported in limit.hit events.
const (
	BoundLineLength = "line_length"       // a line longer than MaxLineBytes
	BoundRate       = "events_per_second" // reading was paused to hold the line rate
	BoundBytes      = "bytes_per_second"  // reading was paused to hold the byte rate
	BoundSchema     = "schema"            // a line that is not a well-formed message
	BoundTextSize   = "message_size"      // a text field was cut
	BoundHandler    = "handler"           // a handler failed; the message was dropped
	BoundSendQueue  = "send_queue"        // the guest is not reading what the host sends
)
