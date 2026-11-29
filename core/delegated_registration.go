package core

import (
	"context"
	"errors"

	"github.com/tbrandenburg/agentiplex/internal/security"
)

// RegisterAgent delegates A2A registration to an authenticated named agent.
// Unlike operator registration, even loopback origins must be explicitly allowed.
func (b *Bus) RegisterAgent(ctx context.Context, id, address string) (Agent, error) {
	owner := callerID(ctx)
	if owner == "" || b.registrationLimits[owner] <= 0 {
		return Agent{}, ErrRegistrationDenied
	}
	u, err := security.ParseHTTPURL(address)
	if err != nil {
		return Agent{}, ErrInvalid
	}
	allowed := false
	for _, raw := range b.cfg.AllowedOrigins {
		if origin, err := security.ParseHTTPURL(raw); err == nil && security.HTTPOrigin(origin) == security.HTTPOrigin(u) {
			allowed = true
			break
		}
	}
	if !allowed {
		return Agent{}, ErrRegistrationDenied
	}
	return b.registerOwned(ctx, id, "a2a", address, owner)
}

// checkRegistration runs under the same admission lock as registry creation and
// removal. Recheck after network I/O; no counter or reservation needs recovery.
func (b *Bus) checkRegistration(id, address, owner string) (Agent, bool, error) {
	limit := b.registrationLimits[owner]
	if limit <= 0 || id == security.RoleOperator || id == security.RoleViewer {
		return Agent{}, false, ErrRegistrationDenied
	}
	if _, declared := b.registrationLimits[id]; declared {
		return Agent{}, false, ErrRegistrationDenied
	}
	old, err := b.Agent(id)
	if err == nil {
		if old.RegisteredBy == owner && protocolOf(old.Protocol) == "a2a" && sameCard(address, old.CardURL) {
			return old, true, nil
		}
		return Agent{}, false, ErrConflict
	}
	if !errors.Is(err, ErrNotFound) {
		return Agent{}, false, err
	}
	agents, err := b.Agents("", "")
	if err != nil {
		return Agent{}, false, err
	}
	used := 0
	for _, a := range agents {
		if a.RegisteredBy == owner {
			used++
		}
	}
	if used >= limit {
		return Agent{}, false, ErrRegistrationLimit
	}
	return Agent{}, false, nil
}

// UnregisterAgent removes only the authenticated caller's own registration.
// A lowered limit does not prevent an owner from releasing existing capacity.
func (b *Bus) UnregisterAgent(ctx context.Context, id string) error {
	owner := callerID(ctx)
	if owner == "" {
		return ErrRegistrationDenied
	}
	return b.removeAgent(ctx, id, owner)
}
