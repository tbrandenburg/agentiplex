package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/tbrandenburg/agentiplex/internal/adapters/ahp"
	"github.com/tbrandenburg/agentiplex/internal/adapters/execution"
	cat "github.com/tbrandenburg/agentiplex/internal/catalog"
)

// resolve validates the adapter's opaque target and capacity boundary.
func (b *Bus) resolve(ctx context.Context, protocol, address string) (execution.AgentInfo, binding, error) {
	protocol = protocolOf(protocol)
	a := b.adapters[protocol]
	if a == nil {
		return execution.AgentInfo{}, binding{}, fmt.Errorf("%w: unsupported execution protocol %q", ErrInvalid, protocol)
	}
	info, err := a.ResolveAgent(ctx, address)
	if err != nil {
		return execution.AgentInfo{}, binding{}, err
	}
	key := a.CapacityKey(info.Target)
	if info.Address == "" || info.Target == "" || key == "" {
		return execution.AgentInfo{}, binding{}, fmt.Errorf("%w: incomplete execution binding", ErrInvalid)
	}
	return info, binding{protocol, info.Address, info.Target, key}, nil
}

// Register retains the existing A2A registration entry point.
func (b *Bus) Register(ctx context.Context, id, url string) (Agent, error) {
	return b.register(ctx, id, "a2a", url)
}

// RegisterBinding is the operator registration entry point: an A2A URL, an
// existing AHP chat (host+chat), a new session in an approved running ACP runtime (runtime+cwd) or, when the daemon owner enabled it, a dedicated ACP child process (command+cwd). The binding parameters are mutually exclusive.
func (b *Bus) RegisterBinding(ctx context.Context, id, protocol, url, host, chat, runtime, cwd string, command []string) (Agent, error) {
	switch protocol {
	case "", "a2a":
		if url == "" || host != "" || chat != "" || runtime != "" || cwd != "" || command != nil {
			return Agent{}, fmt.Errorf("%w: a2a requires only url", ErrInvalid)
		}
		return b.register(ctx, id, "a2a", url)
	case "ahp":
		if host == "" || chat == "" || url != "" || runtime != "" || cwd != "" || command != nil {
			return Agent{}, fmt.Errorf("%w: ahp requires host and chat, not url", ErrInvalid)
		}
		address, err := ahp.Address(host, chat)
		if err != nil {
			return Agent{}, fmt.Errorf("%w: %v", ErrInvalid, err)
		}
		return b.register(ctx, id, "ahp", address)
	case "acp":
		if cwd == "" || url != "" || host != "" || chat != "" || (runtime == "") == (command == nil) {
			return Agent{}, fmt.Errorf("%w: acp requires cwd and exactly one of runtime or command", ErrInvalid)
		}
		if command != nil {
			return b.registerCommandACP(ctx, id, cwd, command)
		}
		return b.registerACP(ctx, id, runtime, cwd)
	}
	return Agent{}, fmt.Errorf("%w: unsupported protocol %q", ErrInvalid, protocol)
}

func (b *Bus) register(ctx context.Context, id, protocol, address string) (Agent, error) {
	return b.registerOwned(ctx, id, protocol, address, "")
}

func (b *Bus) registerOwned(ctx context.Context, id, protocol, address, owner string) (Agent, error) {
	if !validID.MatchString(id) {
		return Agent{}, fmt.Errorf("%w: invalid agent ID", ErrInvalid)
	}
	if owner != "" {
		b.mu.Lock()
		a, found, err := b.checkRegistration(id, address, owner)
		b.mu.Unlock()
		if err != nil || found {
			return a, err
		}
	}
	info, ref, err := b.resolve(ctx, protocol, address)
	if err != nil {
		return Agent{}, fmt.Errorf("%w: agent resolution or validation failed: %v", ErrInvalid, err)
	}
	now := time.Now().UTC()
	a := Agent{ID: id, RegisteredBy: owner, Protocol: ref.protocol, CardURL: ref.address, Endpoint: ref.target, Capacity: ref.capacity, Metadata: &info.Metadata, UpdatedAt: now, Reachability: "reachable", ObservedAt: &now}
	if ref.protocol == "a2a" {
		a.Card = info.Native
	}
	raw, err := json.Marshal(a)
	if err != nil {
		return Agent{}, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err = ctx.Err(); err != nil {
		return Agent{}, err
	}
	if owner != "" {
		old, found, err := b.checkRegistration(id, address, owner)
		if err != nil || found {
			return old, err
		}
	}
	_, err = b.store.Registry.Create(id, raw)
	if errors.Is(err, nats.ErrKeyExists) {
		return Agent{}, ErrConflict
	}
	if err != nil {
		return Agent{}, err
	}
	b.emit("agent.registered", id, "", owner)
	return a, nil
}

func (b *Bus) Agent(id string) (Agent, error) {
	if !validID.MatchString(id) {
		return Agent{}, ErrInvalid
	}
	a, _, err := read[Agent](b.store.Registry, id)
	if err == nil {
		err = a.loadMetadata()
	}
	if a.Reachability == "" {
		a.Reachability = "unknown"
	}
	return a, err
}

func (b *Bus) Agents(skill, tag string) ([]Agent, error) { return b.Discover(skill, tag, "") }

func (b *Bus) Discover(skill, tag, group string) ([]Agent, error) {
	members := map[string]bool{}
	if group != "" {
		c, err := b.Collection("group", group)
		if err != nil {
			return nil, err
		}
		for _, id := range c.Members {
			members[id] = true
		}
	}
	ks, err := keys(b.store.Registry)
	if err != nil {
		return nil, err
	}
	sort.Strings(ks)
	out := []Agent{}
	for _, id := range ks {
		if group != "" && !members[id] {
			continue
		}
		a, err := b.Agent(id)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if skill != "" || tag != "" {
			found := false
			for _, s := range a.Metadata.Skills {
				if skill != "" && !strings.EqualFold(s.ID, skill) && !strings.EqualFold(s.Name, skill) {
					continue
				}
				if tag != "" {
					ok := false
					for _, t := range s.Tags {
						if strings.EqualFold(t, tag) {
							ok = true
							break
						}
					}
					if !ok {
						continue
					}
				}
				found = true
				break
			}
			if !found {
				continue
			}
		}
		out = append(out, a)
	}
	return out, nil
}

func (b *Bus) Catalog() ([]byte, error) {
	agents, err := b.Agents("", "")
	if err != nil {
		return nil, err
	}
	entries := make([]cat.Entry, 0, len(agents))
	for _, a := range agents {
		if protocolOf(a.Protocol) != "a2a" || len(a.Card) == 0 {
			continue
		}
		tags := []string{}
		seen := map[string]bool{}
		for _, s := range a.Metadata.Skills {
			for _, t := range s.Tags {
				if !seen[t] {
					seen[t] = true
					tags = append(tags, t)
				}
			}
		}
		entries = append(entries, cat.Entry{ID: a.ID, Name: a.Metadata.Name, Description: a.Metadata.Description, URL: a.CardURL, UpdatedAt: a.UpdatedAt.Format(time.RFC3339), Tags: tags})
	}
	return cat.Build(b.cfg.Namespace, entries)
}
