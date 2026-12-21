package core

import (
	"context"
	"fmt"
)

// AbandonTask stops monitoring a known accepted task, or releases an uncertain
// execution reservation after independent confirmation. Use "-" for an unknown
// downstream task ID. It releases only the local reservation. The operator must independently establish that the remote
// execution has stopped; Agentiplex cannot verify or cancel it here.
// Keep the task handle and last result, report uncertainty, never replay.
func (b *Bus) AbandonTask(ctx context.Context, id, taskID string, remoteStopped bool) (Delivery, error) {
	if !validID.MatchString(id) || taskID == "" || !remoteStopped {
		return Delivery{}, ErrInvalid
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if ctx.Err() != nil {
		return Delivery{}, ctx.Err()
	}
	d, err := b.rawDelivery(id)
	if err != nil {
		return Delivery{}, err
	}
	if b.inflight[id] {
		return Delivery{}, fmt.Errorf("%w: delivery currently being observed; retry after the current operation", ErrConflict)
	}
	expected := string(d.TaskID)
	if expected == "" {
		expected = "-"
	}
	if (d.State != "accepted" && d.State != "suspended" && !(d.State == "uncertain" && d.CapacityHeld)) || d.Kind == "broadcast" || expected != taskID {
		return Delivery{}, fmt.Errorf("%w: expected accepted, suspended or capacity-held uncertain execution with matching task ID (use - if unknown)", ErrConflict)
	}
	d.CapacityHeld = false
	d.PendingReply = nil
	if err = b.save(&d, "uncertain", "operator abandoned monitoring after confirming remote stopped; outcome unknown; no automatic replay"); err != nil {
		return Delivery{}, err
	}
	// The next broker redelivery sees the terminal record and acknowledges it.
	b.emit("delivery.abandoned", id, d.State, d.Caller)
	return d, nil
}
