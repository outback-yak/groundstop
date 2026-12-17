package api

// The agent channel's requests (docs/API.md, "The agent channel").

// CodeTooLarge is the error code of a message whose images are over the
// bounds.
const CodeTooLarge = "too_large"

// Image is a picture attached to a message. Data is base64; Mime is one of
// image/png, image/jpeg, image/gif and image/webp.
type Image struct {
	Mime string `json:"mime"`
	Data string `json:"data"`
}

// ChannelMessageRequest is the body of POST messages: MessageRequest with
// the images that may come with it.
type ChannelMessageRequest struct {
	Text   string  `json:"text"`
	Images []Image `json:"images,omitempty"`
}

// ThinkingRequest is the body of POST thinking.
type ThinkingRequest struct {
	Level string `json:"level"`
}

// ApprovalModeRequest is the body of POST approval-mode: "auto" or "ask".
type ApprovalModeRequest struct {
	Mode string `json:"mode"`
}

// AnswerRequest is the body of POST approvals/{id}. Approve must be given.
type AnswerRequest struct {
	Approve *bool `json:"approve"`
}

// CompactRequest is the body of POST compact. It may be empty.
type CompactRequest struct {
	Keep string `json:"keep,omitempty"`
}

// AutoCompactionRequest is the body of POST auto-compaction. Enabled must be
// given.
type AutoCompactionRequest struct {
	Enabled *bool `json:"enabled"`
}

// The data of the events of GET live. All text in them is the guest's.
type (
	LiveSnapshot struct {
		Text     string `json:"text"`
		Thinking string `json:"thinking"`
		Activity string `json:"activity"`
	}
	LiveDelta struct {
		Delta string `json:"delta"`
	}
	LiveActivity struct {
		Text string `json:"text"`
	}
)
