package a2a

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	proto "github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/tbrandenburg/agentiplex/internal/adapters/execution"
)

var _ execution.Adapter = (*Client)(nil)

func (c *Client) ResolveAgent(ctx context.Context, address string) (execution.AgentInfo, error) {
	card, address, target, err := c.Resolve(ctx, address)
	if err != nil {
		return execution.AgentInfo{}, err
	}
	raw, err := json.Marshal(card)
	if err != nil {
		return execution.AgentInfo{}, err
	}
	metadata := execution.Metadata{Name: card.Name, Description: card.Description}
	for _, skill := range card.Skills {
		metadata.Skills = append(metadata.Skills, execution.Skill{ID: skill.ID, Name: skill.Name, Tags: skill.Tags})
	}
	return execution.AgentInfo{Address: address, Target: target, Metadata: metadata, Native: raw}, nil
}

// Preserve the existing one-active-execution-per-endpoint rule, including
// aliases of the same endpoint.
func (c *Client) CapacityKey(target string) string { return target }

func (c *Client) Submit(ctx context.Context, req execution.Request) (*execution.Result, error) {
	result, err := c.send(ctx, req.Target, req.ID, req.Text, req.TaskID, req.ContextID)
	if err != nil {
		return nil, err
	}
	return normalizeSubmission(result), nil
}

func normalizeSubmission(result proto.SendMessageResult) *execution.Result {
	switch r := result.(type) {
	case *proto.Message:
		if r == nil {
			return &execution.Result{State: "uncertain", Detail: "empty A2A message"}
		}
		raw, _ := json.Marshal(r)
		return &execution.Result{State: "completed", ContextID: r.ContextID, Native: raw}
	case *proto.Task:
		return normalizeTask(r)
	default:
		return &execution.Result{State: "uncertain", Detail: "unsupported A2A response"}
	}
}

func normalizeTask(t *proto.Task) *execution.Result {
	if t == nil || t.ID == "" {
		return &execution.Result{State: "uncertain", Detail: "missing downstream task ID"}
	}
	raw, _ := json.Marshal(t)
	r := &execution.Result{ID: string(t.ID), ContextID: t.ContextID, Native: raw, Observed: true}
	switch t.Status.State {
	case proto.TaskStateCompleted:
		r.State = "completed"
	case proto.TaskStateFailed, proto.TaskStateCanceled, proto.TaskStateRejected:
		r.State, r.Detail = "failed", string(t.Status.State)
		if message := t.Status.Message; message != nil {
			for _, part := range message.Parts {
				if part == nil {
					continue
				}
				text := strings.Join(strings.Fields(part.Text()), " ")
				if text == "" {
					continue
				}
				// Keep the diagnostic short; the full native result remains available.
				if runes := []rune(text); len(runes) > 512 {
					text = string(runes[:512]) + "…"
				}
				r.Detail += ": " + text
				break
			}
		}
	case proto.TaskStateInputRequired:
		r.State, r.Detail = "input-required", "operator action required at target"
	case proto.TaskStateAuthRequired:
		r.State, r.Detail = "auth-required", "target authentication required"
	case proto.TaskStateSubmitted, proto.TaskStateWorking:
		r.State, r.Detail = "accepted", "downstream task active"
	default:
		r.State, r.Detail = "uncertain", "unknown downstream task state"
	}
	return r
}

func (c *Client) Observe(ctx context.Context, ref execution.Ref) (*execution.Result, error) {
	t, err := c.Task(ctx, ref.Target, proto.TaskID(ref.ID))
	if errors.Is(err, proto.ErrTaskNotFound) || (err == nil && t != nil && string(t.ID) != ref.ID) {
		return nil, execution.ErrLost
	}
	if err != nil || t == nil {
		return nil, err
	}
	return normalizeTask(t), nil
}
