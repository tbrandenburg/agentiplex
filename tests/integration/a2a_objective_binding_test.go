package integration_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2aclient"
	"github.com/tbrandenburg/agentiplex/core"
	"github.com/tbrandenburg/agentiplex/internal/api"
	"github.com/tbrandenburg/agentiplex/internal/security"
)

type binding struct {
	name string
	c    *a2aclient.Client
}

func objectiveServer(t *testing.T, b *core.Bus) (*httptest.Server, []binding) {
	t.Helper()
	s := httptest.NewServer(nil)
	s.Config.Handler = api.Handler(b, "http://"+s.Listener.Addr().String())
	t.Cleanup(s.Close)
	return s, []binding{{"jsonrpc", rpcClient(t, s.URL, s.Client())}, {"rest", restClient(t, s.URL, s.Client())}}
}

func objectiveTeam(t *testing.T, b *core.Bus) []chan struct{} {
	t.Helper()
	lead, release := followAgent(t, 2)
	if _, err := b.Register(context.Background(), "lead", lead.srv.URL); err != nil {
		t.Fatal(err)
	}
	return release
}

// finishObjective drives both turns and the explicit resolution.
func finishObjective(t *testing.T, b *core.Bus, id a2a.TaskID, release []chan struct{}, verdict string) {
	t.Helper()
	first := awaitFollowTurn(t, b, string(id), 1)
	releaseFollow(release[0])
	wait(t, b, first.ID, "completed")
	second := awaitFollowTurn(t, b, string(id), 2)
	if got, _ := b.GetTask(context.Background(), &a2a.GetTaskRequest{ID: id}); got.Status.State != a2a.TaskStateWorking {
		t.Fatalf("first delivery completed the task: %s", got.Status.State)
	}
	if _, err := b.ResolveFollow(context.Background(), string(id), second.ID, "done", verdict); err != nil {
		t.Fatal(err)
	}
	releaseFollow(release[1])
}

func TestObjectiveStreamAndObserveOverBothBindings(t *testing.T) {
	for _, name := range []string{"jsonrpc", "rest"} {
		t.Run(name, func(t *testing.T) {
			cfg := config(t)
			cfg.HealthInterval = 0
			b := open(t, cfg)
			release := objectiveTeam(t, b)
			_, bs := objectiveServer(t, b)
			c := bs[0].c
			if name == "rest" {
				c = bs[1].c
			}
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			m := a2a.NewMessage(a2a.MessageRoleUser, a2a.NewTextPart("Review the design and recommend."))
			m.ID = "obj-" + name
			events := make(chan a2a.Event, 64)
			errc := make(chan error, 1)
			go func() {
				defer close(events)
				for ev, err := range c.SendStreamingMessage(ctx, &a2a.SendMessageRequest{Message: m}) {
					if err != nil {
						errc <- err
						return
					}
					events <- ev
				}
				errc <- nil
			}()
			first, ok := (<-events).(*a2a.Task)
			if !ok || first.Status.State.Terminal() {
				t.Fatalf("first event %+v", first)
			}
			finishObjective(t, b, first.ID, release, "Adopt with a review gate.")
			var all []a2a.Event
			for ev := range events {
				all = append(all, ev)
			}
			if err := <-errc; err != nil || len(all) < 2 {
				t.Fatalf("stream %v %v", all, err)
			}
			art, ok1 := all[len(all)-2].(*a2a.TaskArtifactUpdateEvent)
			last, ok2 := all[len(all)-1].(*a2a.TaskStatusUpdateEvent)
			if !ok1 || !ok2 || art.Artifact.Parts[0].Text() != "Adopt with a review gate." || last.Status.State != a2a.TaskStateCompleted {
				t.Fatalf("final events %+v %+v", all[len(all)-2], all[len(all)-1])
			}
			for _, o := range bs {
				got := nativeTask(t, o.c, first.ID)
				blocking := nativeSend(t, o.c, &a2a.SendMessageRequest{Message: m})
				if got.Status.State != a2a.TaskStateCompleted || artifactText(got) != "Adopt with a review gate." ||
					blocking.ID != first.ID || artifactText(blocking) != artifactText(got) {
					t.Fatalf("%s observation: %+v %+v", o.name, got, blocking)
				}
			}
		})
	}
}

func TestObjectiveDisconnectKeepsWorkAndSubscribeReattaches(t *testing.T) {
	for _, bi := range []int{0, 1} {
		cfg := config(t)
		cfg.HealthInterval = 0
		b := open(t, cfg)
		release := objectiveTeam(t, b)
		_, bs := objectiveServer(t, b)
		o := bs[bi]
		t.Run(o.name, func(t *testing.T) {
			sctx, disconnect := context.WithCancel(context.Background())
			m := a2a.NewMessage(a2a.MessageRoleUser, a2a.NewTextPart("Long objective."))
			m.ID = "disc-" + o.name
			var id a2a.TaskID
			for ev, err := range o.c.SendStreamingMessage(sctx, &a2a.SendMessageRequest{Message: m}) {
				task, ok := ev.(*a2a.Task)
				if err != nil || !ok {
					t.Fatalf("first event %v %v", ev, err)
				}
				id = task.ID
				break
			}
			disconnect()
			awaitFollowTurn(t, b, string(id), 1)
			if got := nativeTask(t, o.c, id); got.Status.State != a2a.TaskStateWorking {
				t.Fatalf("disconnect changed state to %s", got.Status.State)
			}
			if _, err := o.c.CancelTask(context.Background(), &a2a.CancelTaskRequest{ID: id}); !errors.Is(err, a2a.ErrTaskNotCancelable) {
				t.Fatalf("cancel while work runs: %v", err)
			}
			rctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			var last a2a.Event
			var art *a2a.TaskArtifactUpdateEvent
			var subErr error
			done := make(chan struct{})
			go func() {
				defer close(done)
				for ev, err := range o.c.SubscribeToTask(rctx, &a2a.SubscribeToTaskRequest{ID: id}) {
					if err != nil {
						subErr = err
						return
					}
					if a, ok := ev.(*a2a.TaskArtifactUpdateEvent); ok {
						art = a
					}
					last = ev
				}
			}()
			finishObjective(t, b, id, release, "Verdict after reattach")
			<-done
			if subErr != nil {
				t.Fatal(subErr)
			}
			st, ok := last.(*a2a.TaskStatusUpdateEvent)
			if art == nil || !ok || st.Status.State != a2a.TaskStateCompleted || art.Artifact.Parts[0].Text() != "Verdict after reattach" {
				t.Fatalf("reattach end %+v %+v", art, last)
			}
			for _, err := range o.c.SubscribeToTask(rctx, &a2a.SubscribeToTaskRequest{ID: id}) {
				if !errors.Is(err, a2a.ErrUnsupportedOperation) {
					t.Fatalf("terminal subscribe: %v", err)
				}
			}
		})
	}
}

func TestObjectiveImmediateReturnAndListOverBothBindings(t *testing.T) {
	cfg := config(t)
	cfg.HealthInterval = 0
	b := open(t, cfg)
	release := objectiveTeam(t, b)
	_, bs := objectiveServer(t, b)
	m := a2a.NewMessage(a2a.MessageRoleUser, a2a.NewTextPart("Quick look."))
	m.ID = "imm"
	task := nativeSend(t, bs[1].c, &a2a.SendMessageRequest{Message: m, Config: &a2a.SendMessageConfig{ReturnImmediately: true}})
	if task.Status.State.Terminal() || len(task.History) != 1 {
		t.Fatalf("immediate task %+v", task)
	}
	for _, o := range bs {
		l, err := o.c.ListTasks(context.Background(), &a2a.ListTasksRequest{})
		if err != nil || len(l.Tasks) != 1 || l.Tasks[0].ID != task.ID {
			t.Fatalf("%s list %+v %v", o.name, l, err)
		}
	}
	finishObjective(t, b, task.ID, release, "ok")
	awaitTaskState(t, b, task.ID, a2a.TaskStateCompleted)
}

func TestObjectiveListIsCallerScopedInSecureMode(t *testing.T) {
	b := open(t, config(t))
	objectiveTeam(t, b)
	dir := t.TempDir()
	op, alpha := strings.Repeat("o", 48), strings.Repeat("a", 48)
	auth, err := security.New(security.Config{OperatorFile: secretFile(t, dir, "op", op), AgentFiles: map[string]string{"alpha": secretFile(t, dir, "alpha", alpha)}})
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewUnstartedServer(nil)
	public := "https://" + s.Listener.Addr().String()
	s.Config.Handler = api.HandlerBrowser(b, nil, public, false, auth, nil)
	s.StartTLS()
	defer s.Close()
	as := func(token string) *http.Client {
		return &http.Client{Transport: authenticatedTransport{base: s.Client().Transport, token: token}, Timeout: 20 * time.Second}
	}
	m := a2a.NewMessage(a2a.MessageRoleUser, a2a.NewTextPart("Operator objective."))
	m.ID = "sec-obj"
	opRest := restClient(t, public, as(op))
	task := nativeSend(t, opRest, &a2a.SendMessageRequest{Message: m, Config: &a2a.SendMessageConfig{ReturnImmediately: true}})
	for name, c := range map[string]*a2aclient.Client{"rest": restClient(t, public, as(alpha)), "jsonrpc": rpcClient(t, public, as(alpha))} {
		l, err := c.ListTasks(context.Background(), &a2a.ListTasksRequest{})
		if err != nil || len(l.Tasks) != 0 {
			t.Fatalf("%s: agent must not list operator tasks: %+v %v", name, l, err)
		}
		if _, err := c.CancelTask(context.Background(), &a2a.CancelTaskRequest{ID: task.ID}); !errors.Is(err, a2a.ErrTaskNotFound) {
			t.Fatalf("%s: foreign cancel: %v", name, err)
		}
		if _, err := c.SendMessage(context.Background(), &a2a.SendMessageRequest{Message: m}); err == nil {
			t.Fatalf("%s: agent objective admission must be refused", name)
		}
	}
	for name, c := range map[string]*a2aclient.Client{"rest": opRest, "jsonrpc": rpcClient(t, public, as(op))} {
		if l, err := c.ListTasks(context.Background(), &a2a.ListTasksRequest{}); err != nil || len(l.Tasks) != 1 {
			t.Fatalf("%s: operator list %+v %v", name, l, err)
		}
	}
}

func TestObjectiveRawRESTWireAndCard(t *testing.T) {
	cfg := config(t)
	cfg.HealthInterval = 0
	b := open(t, cfg)
	objectiveTeam(t, b)
	s, _ := objectiveServer(t, b)
	card, err := http.Get(s.URL + "/.well-known/agent-card.json")
	if err != nil {
		t.Fatal(err)
	}
	defer card.Body.Close()
	var raw struct {
		Capabilities struct{ Streaming, PushNotifications bool }
		Skills       []struct{ ID string }
		DefaultIn    []string `json:"defaultInputModes"`
		DefaultOut   []string `json:"defaultOutputModes"`
	}
	if err := decodeJSON(card.Body, &raw); err != nil {
		t.Fatal(err)
	}
	if !raw.Capabilities.Streaming || raw.Capabilities.PushNotifications || strings.Join(raw.DefaultIn, ",") != "text/plain,application/json" ||
		strings.Join(raw.DefaultOut, ",") != "text/plain,application/json" || len(raw.Skills) != 4 || raw.Skills[0].ID != "team-objective" {
		t.Fatalf("card %+v", raw)
	}
	body := `{"message":{"messageId":"raw-1","role":"ROLE_USER","parts":[{"text":"Plain objective."}]}}`
	req, _ := http.NewRequest("POST", s.URL+"/a2a/rest/message:stream", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("A2A-Version", "1.0")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	resp, err := s.Client().Do(req.WithContext(ctx))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("stream response %d %v", resp.StatusCode, resp.Header)
	}
	sc := bufio.NewScanner(resp.Body)
	var data string
	for sc.Scan() && data == "" {
		if strings.HasPrefix(sc.Text(), "data:") {
			data = sc.Text()
		}
	}
	if !strings.Contains(data, `"task"`) || !strings.Contains(data, "TASK_STATE_SUBMITTED") {
		t.Fatalf("first SSE data %q %v", data, sc.Err())
	}
}

func decodeJSON(r io.Reader, v any) error { return json.NewDecoder(r).Decode(v) }
