package core

import (
	"fmt"

	"github.com/a2aproject/a2a-go/v2/a2a"
)

// objectiveTask renders the delivery record of a team objective as a native
// task. Individual turns never complete it: only an explicit resolution does.
// Failed covers every non-success end, including a blocked resolution; no
// clarification path exists, so INPUT_REQUIRED is never used.
func objectiveTask(d Delivery, history *int) *a2a.Task {
	contextID := d.TaskContext
	if contextID == "" {
		contextID = "ctx-" + d.ID
	}
	task := &a2a.Task{ID: a2a.TaskID(d.ID), ContextID: contextID, Status: a2a.TaskStatus{Timestamp: &d.UpdatedAt}}
	turns := 0
	if d.Follow != nil {
		turns = len(d.Follow.Turns)
	}
	text := d.Detail
	switch d.State {
	case "continuing":
		task.Status.State, text = a2a.TaskStateSubmitted, ""
		if turns > 0 {
			task.Status.State, text = a2a.TaskStateWorking, fmt.Sprintf("turn %d started", turns)
		}
	case "completed":
		task.Status.State, text = a2a.TaskStateCompleted, ""
		if r := d.Follow.Resolution; r != nil {
			task.Artifacts = []*a2a.Artifact{{ID: a2a.ArtifactID("verdict-" + d.ID), Name: "verdict", Description: "Resolution recorded by the team", Parts: a2a.ContentParts{a2a.NewTextPart(r.Text)}}}
		}
	case "canceled":
		task.Status.State = a2a.TaskStateCanceled
	default:
		task.Status.State = a2a.TaskStateFailed
		if d.State == "uncertain" {
			text = "Agentiplex cannot confirm the downstream outcome; automatic replay is disabled. " + text
		}
	}
	if text != "" {
		task.Status.Message = a2a.NewMessageForTask(a2a.MessageRoleAgent, task, a2a.NewTextPart(text))
		task.Status.Message.ID = fmt.Sprintf("status-%s-%d", d.ID, d.UpdatedAt.UnixNano())
	}
	task.Metadata = map[string]any{ingressMetadata: map[string]any{
		"deliveryId": d.ID, "deliveryState": d.State, "target": d.Target, "operation": "objective", "turns": turns,
	}}
	if history == nil || *history > 0 {
		m := a2a.NewMessageForTask(a2a.MessageRoleUser, task, a2a.NewTextPart(d.Text))
		m.ID = d.IngressMessageID
		task.History = []*a2a.Message{m}
	}
	return task
}
