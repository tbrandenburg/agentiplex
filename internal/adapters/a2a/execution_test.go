package a2a

import (
	"encoding/json"
	"testing"

	proto "github.com/a2aproject/a2a-go/v2/a2a"
)

func TestNormalizeTask(t *testing.T) {
	cases := []struct {
		state proto.TaskState
		want  string
	}{
		{proto.TaskStateSubmitted, "accepted"},
		{proto.TaskStateWorking, "accepted"},
		{proto.TaskStateCompleted, "completed"},
		{proto.TaskStateFailed, "failed"},
		{proto.TaskStateCanceled, "failed"},
		{proto.TaskStateRejected, "failed"},
		{proto.TaskStateInputRequired, "input-required"},
		{proto.TaskStateAuthRequired, "auth-required"},
		{proto.TaskState("unknown"), "uncertain"},
	}
	for _, tc := range cases {
		t.Run(string(tc.state), func(t *testing.T) {
			task := &proto.Task{ID: "task-1", ContextID: "context-1", Status: proto.TaskStatus{State: tc.state}}
			r := normalizeTask(task)
			if r.State != tc.want || r.ID != "task-1" || r.ContextID != "context-1" || !r.Observed {
				t.Fatalf("unexpected normalized result: %+v", r)
			}
			raw, err := json.Marshal(task)
			if err != nil || string(raw) != string(r.Native) {
				t.Fatalf("native result changed: %s (%v)", r.Native, err)
			}
		})
	}
}

func TestNormalizeMissingTask(t *testing.T) {
	for _, task := range []*proto.Task{nil, {}} {
		r := normalizeTask(task)
		if r.State != "uncertain" || r.Observed || r.ID != "" {
			t.Fatalf("unexpected normalized result: %+v", r)
		}
	}
}

func TestNormalizeImmediateMessage(t *testing.T) {
	message := proto.NewMessage(proto.MessageRoleAgent, proto.NewTextPart("done"))
	message.ContextID = "context-1"
	r := normalizeSubmission(message)
	if r.State != "completed" || r.ContextID != "context-1" || r.Observed {
		t.Fatalf("unexpected normalized result: %+v", r)
	}
	raw, err := json.Marshal(message)
	if err != nil || string(raw) != string(r.Native) {
		t.Fatalf("native response changed: %s (%v)", r.Native, err)
	}
}
