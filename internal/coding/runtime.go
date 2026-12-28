// Package coding defines the turn boundary between the task store and coding agents.
package coding

import "context"

const Builtin = "builtin"

func AgentID(id string) string {
	if id == "" {
		return Builtin
	}
	return id
}

type Capabilities struct {
	Streaming, Resume, Models, Approvals, FileChanges, Undo bool
}

type Options struct{ Project, SessionID, Model string }

type Step struct {
	Kind, Target, Detail string
	Error                string `json:",omitempty"`
	Input                string `json:",omitempty"`
	Output               string `json:",omitempty"`
}

// SessionID is emitted before executing tools so an interrupted task can resume.
type Event struct {
	Models           []string
	SessionID, Delta string
	Step             *Step
}

type Approval struct{ Kind, Detail string }
type Turn struct {
	Prompt  string
	Emit    func(Event) error
	Approve func(context.Context, Approval) bool
}

type Result struct {
	Text  string
	Files []string
	Steps []Step
}

type Runtime interface {
	Capabilities() Capabilities
	Open(context.Context, Options) (Session, error)
}

// A session owns resources for one turn. Cancel via the Send context.
// Closing it must not delete the provider's persisted conversation.
type Session interface {
	Send(context.Context, Turn) (Result, error)
	Close()
}
