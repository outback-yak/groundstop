package onboard

// The states of a step.
const (
	// Done: nothing to do.
	Done = "done"
	// Todo: something is missing, and Do says the command that brings it.
	Todo = "todo"
	// Blocked: it cannot be done on this computer, or not before an earlier
	// step is.
	Blocked = "blocked"
)

// The steps, in order. Each needs the ones before it.
const (
	StepComputer = "computer"
	StepDaemon   = "daemon"
	StepParts    = "parts"
	StepModel    = "model"
	StepSandbox  = "sandbox"
)

// FirstTask is what the first sandbox is asked: small, and its answer shows
// what a sandbox is.
const FirstTask = "Write hello.txt with one line that says hello. Then tell me, in three short lines, what you can and cannot reach from where you run."

// Check is one thing that was looked at. Fix says what to do when it is not
// OK.
type Check struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
	Fix    string `json:"fix,omitempty"`
}

// Step is one thing a computer needs before its first sandbox.
type Step struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	State string `json:"state"`
	// Summary says where the step stands in a line.
	Summary string `json:"summary"`
	// Do is the command that does the step, when it is to do. Setup runs
	// the same.
	Do     string  `json:"do,omitempty"`
	Checks []Check `json:"checks,omitempty"`
}

// Report is where a computer stands: what "groundstop setup" prints and the
// web app's welcome page shows (GET /v1/onboarding).
type Report struct {
	Steps []Step `json:"steps"`
	// Advice is which model suits this computer, when the models could be
	// read.
	Advice *Advice `json:"advice,omitempty"`
	// Ready says a sandbox can be started and has a model to talk to.
	Ready bool `json:"ready"`
}

// Step returns the step with an identifier, or nil.
func (r *Report) Step(id string) *Step {
	for i := range r.Steps {
		if r.Steps[i].ID == id {
			return &r.Steps[i]
		}
	}
	return nil
}

// Settle sets each step's state from its checks where the caller left it
// open, says whether the computer is ready, and blocks the first sandbox
// until it is. The computer's own step does not stand in the way unless it
// is blocked: a warning there, such as a folder missing from PATH, stops
// nothing.
func (r *Report) Settle() {
	for i := range r.Steps {
		s := &r.Steps[i]
		if s.State != "" {
			continue
		}
		s.State = Done
		for _, c := range s.Checks {
			if !c.OK {
				s.State = Todo
			}
		}
	}
	r.Ready = true
	for _, s := range r.Steps {
		switch {
		case s.ID == StepSandbox:
		case s.ID == StepComputer && s.State != Blocked:
		case s.State != Done:
			r.Ready = false
		}
	}
	if s := r.Step(StepSandbox); s != nil && s.State != Done && !r.Ready {
		s.State, s.Do = Blocked, ""
		s.Summary = "after the steps above"
	}
}
