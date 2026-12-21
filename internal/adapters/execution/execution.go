// Package execution defines the outbound execution boundary used by the
// collaboration core. Protocol clients own interpretation of native responses.
package execution

import (
	"context"
	"encoding/json"
	"errors"
)

// ErrLost means an accepted execution can no longer be identified. It is not
// permission to submit it again.
var ErrLost = errors.New("execution lost")

// Metadata is the small discovery projection shared by all agents.
type Metadata struct {
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Skills      []Skill `json:"skills,omitempty"`
}

type Skill struct {
	ID   string   `json:"id"`
	Name string   `json:"name"`
	Tags []string `json:"tags,omitempty"`
}

// AgentInfo carries a resolved target and optional native registration document.
type AgentInfo struct {
	Address  string
	Target   string
	Metadata Metadata
	Native   json.RawMessage
}

type Request struct {
	Target    string
	ID        string
	Text      string
	TaskID    string // nonempty only for a native same-task continuation
	ContextID string
}

type Ref struct {
	Target string
	ID     string
}

// Result is a normalized execution snapshot. ID is an opaque execution
// reference; ContextID is optional conversation correlation. The native
// response is retained unchanged for callers.
type Result struct {
	ID        string
	ContextID string
	State     string
	Detail    string
	Native    json.RawMessage
	Observed  bool
}

// Adapter is the minimal outbound boundary. ResolveAgent must resolve an
// existing binding without activating it. CapacityKey is deterministic across
// restart and must identify aliases of the same execution capacity.
// Submit must return promptly once a long-running execution is accepted;
// a submission error may conceal execution and is not permission to replay.
// Observe never starts work. Transient errors retain the known reference;
// ErrLost means the reference cannot be reconciled, not that replay is safe.
type Adapter interface {
	ResolveAgent(context.Context, string) (AgentInfo, error)
	CapacityKey(target string) string
	Submit(context.Context, Request) (*Result, error)
	Observe(context.Context, Ref) (*Result, error)
}
