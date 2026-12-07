package core

import (
	"fmt"
	"strings"

	"github.com/tbrandenburg/agentiplex/internal/adapters/ahp"
)

// Install the AHP adapter before workers (the adapter map is immutable once
// workers run) and revalidate every persisted binding, whether declared
// statically or registered at runtime. Bindings never silently retarget; a
// statically declared binding must still match its persisted registration.
func (b *Bus) configureAHP(reg Registry) error {
	agents, err := b.Agents("", "")
	if err != nil {
		return err
	}
	files, err := reg.OutboundTokenFiles(b.cfg.OutboundTokenFiles)
	if err != nil {
		return err
	}
	client, err := ahp.New(b.cfg.AllowedOrigins, files, b.cfg.OutboundCAFile)
	if err != nil {
		return err
	}
	for _, a := range agents {
		spec, declared := reg.Agents[a.ID]
		if a.Protocol != "ahp" {
			if declared && spec.AHPHost != "" {
				return fmt.Errorf("agent %s: refusing to retarget persisted registration", a.ID)
			}
			continue
		}
		host, chat, _ := strings.Cut(a.CardURL, "#")
		address, err := ahp.Address(host, chat)
		if err != nil || address != a.CardURL || address != a.Endpoint {
			return fmt.Errorf("agent %s: invalid persisted AHP binding", a.ID)
		}
		if declared {
			if want, err := ahp.Address(spec.AHPHost, spec.AHPChat); err != nil || want != address {
				return fmt.Errorf("agent %s: refusing to retarget persisted AHP binding", a.ID)
			}
		}
		if err := client.CheckAddress(address); err != nil {
			return fmt.Errorf("agent %s: %w", a.ID, err)
		}
		if a.Capacity != client.CapacityKey(a.Endpoint) {
			return fmt.Errorf("agent %s: persisted AHP capacity mismatch", a.ID)
		}
	}
	for _, id := range reg.ids() {
		spec := reg.Agents[id]
		if spec.AHPHost == "" {
			continue
		}
		address, _ := ahp.Address(spec.AHPHost, spec.AHPChat)
		if err := client.CheckAddress(address); err != nil {
			return fmt.Errorf("agent %s: %w", id, err)
		}
	}
	b.adapters["ahp"] = client
	return nil
}
