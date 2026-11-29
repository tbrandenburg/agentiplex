package core

import (
	"encoding/json"
	"time"

	"github.com/tbrandenburg/agentiplex/internal/adapters/execution"
)

// AgentMetadata and AgentSkill describe discovery independently of transport.
type AgentMetadata = execution.Metadata
type AgentSkill = execution.Skill

type Agent struct {
	Reachability string `json:"reachability,omitempty"`
	ObservedAt *time.Time `json:"observedAt,omitempty"`
	ID string `json:"id"`
	RegisteredBy string `json:"registeredBy,omitempty"` // authenticated delegated creator; empty for operator registrations
	Protocol string `json:"protocol,omitempty"`
	ACP *ACPBinding `json:"acp,omitempty"` // local session provisioning, not a second registry
	CardURL string `json:"cardUrl"` // registration address (legacy JSON name)
	Endpoint string `json:"endpoint"` // opaque resolved activation target
	Capacity string `json:"capacityKey,omitempty"`
	Metadata *AgentMetadata `json:"metadata,omitempty"`
	Card json.RawMessage `json:"card,omitempty"` // native A2A card; absent for session agents
	UpdatedAt time.Time `json:"updatedAt"`
}

// ACPBinding pins operator configuration and records ambiguous provisioning or execution.
type ACPBinding struct {
	Runtime string `json:"runtime"`
	Cwd string `json:"cwd"`
	ConfigHash string `json:"configHash"`
	Blocked string `json:"blocked,omitempty"`
}

// Older A2A records already contain the discovery metadata in the native card.
// Read just that projection without rewriting durable records.
func (a *Agent) loadMetadata() error {
	if a.Metadata == nil {
		a.Metadata = &AgentMetadata{}
		if len(a.Card) != 0 {
			return json.Unmarshal(a.Card, a.Metadata)
		}
	}
	return nil
}

// binding snapshots the address, activation target and capacity boundary. Its
// fields use the existing record names so old queued/accepted work stays valid.
type binding struct {
	protocol, address, target, capacity string
}

func protocolOf(p string) string {
	if p == "" { return "a2a" }
	return p
}

func (a Agent) binding() binding {
	return binding{protocolOf(a.Protocol), a.CardURL, a.Endpoint, a.Capacity}
}

func (d Delivery) binding() binding {
	return binding{protocolOf(d.Protocol), d.CardURL, d.Endpoint, d.Capacity}
}

func (r binding) key() string {
	if r.target == "" { return "" }
	key := r.capacity
	if key == "" { key = r.target } // old A2A records used the endpoint
	return r.protocol + "\x00" + key
}

func (r binding) same(other binding) bool {
	return r.protocol == other.protocol && r.address == other.address &&
		r.target == other.target && r.key() == other.key()
}

func (d *Delivery) bind(r binding) {
	d.Protocol, d.CardURL, d.Endpoint, d.Capacity = r.protocol, r.address, r.target, r.capacity
}
