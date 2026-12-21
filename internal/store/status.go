package store

// The parts of a sandbox's state that its features keep: the agent's
// settings, what it has used, what it reached, and what it changed. They
// are written by the supervisor into state.json with the rest of State, and
// the API shows them as they are (SPEC 13).

// Approval is a question the agent asked and waits on, when the sandbox
// asks the user (ApprovalAsk). ID and Prompt are the guest's words.
type Approval struct {
	ID     string `json:"id"`
	Prompt string `json:"prompt"`
	Asked  string `json:"asked"`
}

// Approval modes. In auto, the agent's questions are answered yes at once
// and recorded; in ask, they wait for the user.
const (
	ApprovalAuto = "auto"
	ApprovalAsk  = "ask"
)

// Thinking levels the agent can be set to.
var ThinkingLevels = []string{"off", "low", "medium", "high", "xhigh"}

// Usage is what the agent says it has used. All of it is the agent's claim.
type Usage struct {
	// Tokens over the sandbox's life.
	InputTokens  int64 `json:"input_tokens"`
	OutputTokens int64 `json:"output_tokens"`
	CachedTokens int64 `json:"cached_tokens"`
	// The context of the conversation as it stands.
	ContextTokens int64 `json:"context_tokens"`
	ContextWindow int64 `json:"context_window"`
	// Turns, tool calls and compactions so far.
	Turns       int64 `json:"turns"`
	ToolCalls   int64 `json:"tool_calls"`
	Compactions int64 `json:"compactions"`
	// ThinkingMS is the time spent thinking and ReasoningTokens the tokens
	// of it. The speeds are those of the last turn in tokens a second: of
	// the output, of the thinking, and of reading the prompt, when the agent
	// reports them.
	ThinkingMS         int64   `json:"thinking_ms"`
	ReasoningTokens    int64   `json:"reasoning_tokens,omitempty"`
	OutputPerSecond    float64 `json:"output_per_second,omitempty"`
	ReasoningPerSecond float64 `json:"reasoning_per_second,omitempty"`
	PromptPerSecond    float64 `json:"prompt_per_second,omitempty"`
}

// NetUnrestricted is the Mode of a sandbox whose agent runs on this
// computer itself (SPEC 14.1): no policy applies, and nothing is recorded.
const NetUnrestricted = "unrestricted"

// NetStatus is a sandbox's network policy as it is now, and the counts of
// what the guest asked for (SPEC 7.3). The policy and the counts are the
// host's. Mode is sealed, gated or open, or NetUnrestricted.
type NetStatus struct {
	Mode       string   `json:"mode"`
	Allow      []string `json:"allow"`
	Registries bool     `json:"registries"`
	Reached    int64    `json:"reached"`
	Blocked    int64    `json:"blocked"`
	ModelCalls int64    `json:"model_calls"`
}

// ChangesStatus summarises what the agent changed in its workspace and what
// became of it (SPEC 6).
type ChangesStatus struct {
	// N is the number of the latest change set, 0 when there is none.
	N         int    `json:"n"`
	Collected string `json:"collected,omitempty"`
	// Pending counts files changed and not applied; Held those among them
	// that wait for the user (protected paths); Conflicts those the project
	// folder changed under.
	Pending   int `json:"pending"`
	Held      int `json:"held"`
	Conflicts int `json:"conflicts"`
	// Applied counts files written to the project folder so far.
	Applied int `json:"applied"`
}
