package core

import (
	"fmt"

	"github.com/tbrandenburg/agentiplex/internal/adapters/ahp"
)

// Configure static external chat bindings before workers and before managed
// runtime provisioning. Existing bindings never silently change or disappear.
func (b *Bus) configureAHP(reg Registry) error {
	agents, err := b.Agents("", "")
	if err != nil {
		return err
	}
	needed := false
	for _, spec := range reg.Agents {
		if spec.AHPHost != "" {
			needed = true
		}
	}
	for _, a := range agents {
		spec, declared := reg.Agents[a.ID]
		if a.Protocol != "ahp" {
			if declared && spec.AHPHost != "" {
				return fmt.Errorf("agent %s: refusing to retarget persisted registration", a.ID)
			}
			continue
		}
		address, err := ahp.Address(spec.AHPHost, spec.AHPChat)
		if !declared || err != nil || address != a.CardURL || address != a.Endpoint {
			return fmt.Errorf("agent %s: refusing to retarget or discard persisted AHP binding", a.ID)
		}
		needed = true
	}
	if !needed {
		return nil
	}
	files, err := reg.OutboundTokenFiles(b.cfg.OutboundTokenFiles)
	if err != nil {
		return err
	}
	client, err := ahp.New(b.cfg.AllowedOrigins, files, b.cfg.OutboundCAFile)
	if err != nil {
		return err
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
	for _, a := range agents {
		if a.Protocol == "ahp" && a.Capacity != client.CapacityKey(a.Endpoint) {
			return fmt.Errorf("agent %s: persisted AHP capacity mismatch", a.ID)
		}
	}
	b.adapters["ahp"] = client
	return nil
}
