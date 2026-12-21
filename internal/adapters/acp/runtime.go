// Package acp implements native ACP v1 execution through one stdio agent
// process. Sessions are provisioned explicitly; resolving a binding never
// creates or loads a conversation and observing a turn never submits it.
package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	sdk "github.com/coder/acp-go-sdk"
	"github.com/tbrandenburg/agentiplex/internal/adapters/execution"
)

const maxText = 64 << 10

type Runtime struct {
	id            string
	cmd           *exec.Cmd
	stdin, stdout io.Closer
	conn          *sdk.ClientSideConnection
	ctx           context.Context
	cancel        context.CancelFunc
	done          chan struct{}
	closeOnce     sync.Once
	loadSupported bool

	setupMu  sync.Mutex
	mu       sync.Mutex
	sessions map[string]*session
}

type session struct {
	id       sdk.SessionId
	metadata execution.Metadata
	turn     *turn
	blocked  bool
}

type turn struct {
	result    execution.Result
	text      strings.Builder
	truncated bool
	denied    bool
}

var _ execution.Adapter = (*Runtime)(nil)
var _ sdk.Client = (*Runtime)(nil)

// Start takes an explicitly operator-configured command (not a prompt or
// network-supplied command). The caller owns its environment and working
// directory. The supplied context bounds initialization, not prompt turns.
func Start(ctx context.Context, id string, cmd *exec.Cmd) (*Runtime, error) {
	if id == "" || strings.Contains(id, "/") || cmd == nil {
		return nil, errors.New("invalid ACP runtime")
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, err
	}
	life, cancel := context.WithCancel(context.Background())
	r := &Runtime{id: id, cmd: cmd, stdin: stdin, stdout: stdout, ctx: life, cancel: cancel, done: make(chan struct{}), sessions: map[string]*session{}}
	r.conn = sdk.NewClientSideConnection(r, stdin, stdout)
	// SDK logs and agent stderr must not accidentally expose prompts or tokens
	// through daemon logs. An operator may separately configure cmd.Stderr.
	r.conn.SetLogger(slog.New(slog.NewTextHandler(io.Discard, nil)))
	go func() {
		<-r.conn.Done()
		cancel()
		_ = stdin.Close()
		_ = stdout.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		close(r.done)
	}()
	reply, err := r.conn.Initialize(ctx, sdk.InitializeRequest{ProtocolVersion: 1, ClientInfo: &sdk.Implementation{Name: "agentiplex", Version: "0.1"}})
	if err != nil {
		r.Close()
		return nil, fmt.Errorf("ACP initialize: %w", err)
	}
	if reply.ProtocolVersion != 1 {
		r.Close()
		return nil, fmt.Errorf("unsupported ACP protocol version %d", reply.ProtocolVersion)
	}
	r.loadSupported = reply.AgentCapabilities.LoadSession
	return r, nil
}

func (r *Runtime) Close() {
	r.closeOnce.Do(func() {
		r.cancel()
		_ = r.cmd.Process.Kill()
		_ = r.stdin.Close()
		_ = r.stdout.Close()
		<-r.done
	})
}

func (r *Runtime) target(id sdk.SessionId) string { return r.id + "/" + string(id) }

// NewSession performs explicit provisioning. A failed request may have
// created a session; do not automatically repeat it. Persist the returned
// target and native session ID before admitting any work.
func (r *Runtime) NewSession(ctx context.Context, cwd string, metadata execution.Metadata) (string, error) {
	if !filepath.IsAbs(cwd) {
		return "", errors.New("ACP cwd must be absolute")
	}
	r.setupMu.Lock()
	defer r.setupMu.Unlock()
	if r.ctx.Err() != nil {
		return "", errors.New("ACP runtime disconnected")
	}
	reply, err := r.conn.NewSession(ctx, sdk.NewSessionRequest{Cwd: cwd, McpServers: []sdk.McpServer{}})
	if err != nil {
		return "", fmt.Errorf("ACP session/new outcome unknown: %w", err)
	}
	return r.bindSession(reply.SessionId, metadata)
}

// LoadSession loads the exact persisted native session, if supported. It
// does not prove that any earlier in-flight prompt completed.
func (r *Runtime) LoadSession(ctx context.Context, cwd, id string, metadata execution.Metadata) (string, error) {
	if !filepath.IsAbs(cwd) || id == "" {
		return "", errors.New("invalid ACP session binding")
	}
	if !r.loadSupported {
		return "", errors.New("ACP runtime does not support session/load")
	}
	r.setupMu.Lock()
	defer r.setupMu.Unlock()
	r.mu.Lock()
	existing := r.sessions[r.target(sdk.SessionId(id))]
	r.mu.Unlock()
	if existing != nil {
		return "", errors.New("ACP session already loaded")
	}
	if r.ctx.Err() != nil {
		return "", errors.New("ACP runtime disconnected")
	}
	if _, err := r.conn.LoadSession(ctx, sdk.LoadSessionRequest{Cwd: cwd, SessionId: sdk.SessionId(id), McpServers: []sdk.McpServer{}}); err != nil {
		return "", fmt.Errorf("ACP session/load: %w", err)
	}
	return r.bindSession(sdk.SessionId(id), metadata)
}

func (r *Runtime) bindSession(id sdk.SessionId, metadata execution.Metadata) (string, error) {
	if id == "" {
		return "", errors.New("missing ACP session ID")
	}
	target := r.target(id)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sessions[target] != nil {
		return "", errors.New("duplicate ACP session ID")
	}
	r.sessions[target] = &session{id: id, metadata: metadata}
	return target, nil
}

func (r *Runtime) ResolveAgent(ctx context.Context, address string) (execution.AgentInfo, error) {
	if err := ctx.Err(); err != nil {
		return execution.AgentInfo{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.sessions[address]
	if r.ctx.Err() != nil || s == nil || s.blocked {
		return execution.AgentInfo{}, errors.New("ACP session unavailable")
	}
	return execution.AgentInfo{Address: address, Target: address, Metadata: s.metadata}, nil
}

func (r *Runtime) CapacityKey(target string) string { return target }

// ACP v1 answers session/prompt only at the end of the turn. Reserve the
// session and return an adapter-local in-flight reference immediately.
// "accepted" means locally admitted, not proof the agent received the prompt.
// A worker's transport deadline must not become a prompt lifetime deadline.
func (r *Runtime) Submit(ctx context.Context, req execution.Request) (*execution.Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if req.ID == "" || strings.TrimSpace(req.Text) == "" {
		return nil, errors.New("invalid ACP prompt")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.sessions[req.Target]
	if r.ctx.Err() != nil || s == nil || s.blocked {
		return nil, errors.New("ACP session unavailable")
	}
	if s.turn != nil {
		if s.turn.result.ID == req.ID {
			return snapshot(s.turn), nil
		}
		if s.turn.result.State == "accepted" {
			return nil, errors.New("ACP session already executing")
		}
	}
	t := &turn{result: execution.Result{ID: req.ID, ContextID: string(s.id), State: "accepted", Detail: "ACP turn admitted locally"}}
	s.turn = t
	go r.prompt(s, t, req.Text)
	return snapshot(t), nil
}

func (r *Runtime) prompt(s *session, t *turn, text string) {
	reply, err := r.conn.Prompt(r.ctx, sdk.PromptRequest{SessionId: s.id, Prompt: []sdk.ContentBlock{sdk.TextBlock(text)}})
	r.mu.Lock()
	defer r.mu.Unlock()
	t.result.Observed = true
	if err != nil {
		// A protocol error or a broken pipe can hide side effects. Quarantine
		// this session until explicit operator reconciliation/reconnection.
		t.result.State = "uncertain"
		t.result.Detail = "ACP prompt outcome unknown; no automatic replay"
		// Only record the numeric protocol code, never remote error text/data
		// which can contain credentials, prompts or tool arguments.
		var rpc *sdk.RequestError
		if errors.As(err, &rpc) {
			t.result.Detail += rpcDiagnostic(rpc)
		}
		s.blocked = true
		return
	}
	switch reply.StopReason {
	case sdk.StopReasonEndTurn:
		t.result.State = "completed"
		t.result.Detail = ""
	case sdk.StopReasonMaxTokens, sdk.StopReasonMaxTurnRequests:
		t.result.State = "input-required"
		t.result.Detail = string(reply.StopReason)
	case sdk.StopReasonRefusal, sdk.StopReasonCancelled:
		t.result.State = "failed"
		t.result.Detail = string(reply.StopReason)
	default:
		t.result.State = "uncertain"
		t.result.Detail = "unknown ACP stop reason"
		s.blocked = true
	}
	if t.denied && t.result.State != "uncertain" {
		t.result.State = "input-required"
		t.result.Detail = "ACP permission denied; operator action required"
	}
	raw, err := json.Marshal(reply)
	if err != nil {
		t.result.State = "uncertain"
		t.result.Detail = "invalid ACP prompt response"
		s.blocked = true
		return
	}
	t.result.Native = raw
}

// snapshot retains the ACP response and streamed agent text in a bounded,
// protocol-specific result. Do not invent an A2A task or agent card.
func snapshot(t *turn) *execution.Result {
	out := t.result
	out.Native, _ = json.Marshal(struct {
		Response  json.RawMessage `json:"response,omitempty"`
		Text      string          `json:"text,omitempty"`
		Truncated bool            `json:"truncated,omitempty"`
	}{t.result.Native, t.text.String(), t.truncated})
	return &out
}

func (r *Runtime) Observe(ctx context.Context, ref execution.Ref) (*execution.Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.sessions[ref.Target]
	if s == nil || s.turn == nil || s.turn.result.ID != ref.ID {
		return nil, execution.ErrLost
	}
	if s.turn.result.State == "accepted" && r.ctx.Err() != nil {
		return nil, execution.ErrLost
	}
	return snapshot(s.turn), nil
}

// Only agent-visible text belongs in the delivery result. Loading history,
// tool traces and private reasoning are not copied into a new turn.
func (r *Runtime) SessionUpdate(_ context.Context, p sdk.SessionNotification) error {
	u := p.Update.AgentMessageChunk
	if u == nil || u.Content.Text == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.sessions[r.target(p.SessionId)]
	if s == nil || s.turn == nil || s.turn.result.State != "accepted" {
		return nil
	}
	t := s.turn
	text := u.Content.Text.Text
	// Bound output by bytes while retaining valid UTF-8.
	for _, ch := range text {
		size := len(string(ch))
		if t.text.Len()+size > maxText {
			t.truncated = true
			break
		}
		t.text.WriteRune(ch)
	}
	t.result.Observed = true
	return nil
}

// No automatic approvals or client filesystem/terminal capabilities.
func (r *Runtime) RequestPermission(ctx context.Context, p sdk.RequestPermissionRequest) (sdk.RequestPermissionResponse, error) {
	r.mu.Lock()
	s := r.sessions[r.target(p.SessionId)]
	active := s != nil && s.turn != nil && s.turn.result.State == "accepted"
	if active {
		s.turn.denied = true
	}
	r.mu.Unlock()
	for _, option := range p.Options {
		if string(option.Kind) == "reject_once" {
			return sdk.RequestPermissionResponse{Outcome: sdk.NewRequestPermissionOutcomeSelected(option.OptionId)}, nil
		}
	}
	if active {
		_ = r.conn.Cancel(ctx, sdk.CancelNotification{SessionId: p.SessionId})
	}
	return sdk.RequestPermissionResponse{Outcome: sdk.NewRequestPermissionOutcomeCancelled()}, nil
}

func (*Runtime) ReadTextFile(context.Context, sdk.ReadTextFileRequest) (sdk.ReadTextFileResponse, error) {
	return sdk.ReadTextFileResponse{}, sdk.NewMethodNotFound("fs/read_text_file")
}
func (*Runtime) WriteTextFile(context.Context, sdk.WriteTextFileRequest) (sdk.WriteTextFileResponse, error) {
	return sdk.WriteTextFileResponse{}, sdk.NewMethodNotFound("fs/write_text_file")
}
func (*Runtime) CreateTerminal(context.Context, sdk.CreateTerminalRequest) (sdk.CreateTerminalResponse, error) {
	return sdk.CreateTerminalResponse{}, sdk.NewMethodNotFound("terminal/create")
}
func (*Runtime) KillTerminal(context.Context, sdk.KillTerminalRequest) (sdk.KillTerminalResponse, error) {
	return sdk.KillTerminalResponse{}, sdk.NewMethodNotFound("terminal/kill")
}
func (*Runtime) TerminalOutput(context.Context, sdk.TerminalOutputRequest) (sdk.TerminalOutputResponse, error) {
	return sdk.TerminalOutputResponse{}, sdk.NewMethodNotFound("terminal/output")
}
func (*Runtime) ReleaseTerminal(context.Context, sdk.ReleaseTerminalRequest) (sdk.ReleaseTerminalResponse, error) {
	return sdk.ReleaseTerminalResponse{}, sdk.NewMethodNotFound("terminal/release")
}
func (*Runtime) WaitForTerminalExit(context.Context, sdk.WaitForTerminalExitRequest) (sdk.WaitForTerminalExitResponse, error) {
	return sdk.WaitForTerminalExitResponse{}, sdk.NewMethodNotFound("terminal/wait_for_exit")
}

// Only fixed, allowlisted diagnostic labels are exposed. A runtime may
// include arbitrary sensitive text in either the message or error data.
func rpcDiagnostic(err *sdk.RequestError) string {
	code := fmt.Sprintf(" (ACP error code %d", err.Code)
	data, _ := err.Data.(map[string]any)
	name, _ := data["errorName"].(string)
	switch name {
	case "provider.auth", "provider.rate-limit", "provider.free-limit", "provider.quota", "provider.transport", "provider.internal", "provider.invalid-output", "provider.invalid-request", "provider.unsupported-operation", "provider.unknown", "provider.timeout", "provider.no-route", "permission.rejected", "tool.execution", "ServerUnavailable", "CatalogNotReady", "unknown":
		code += ", " + name
	}
	msg := strings.ToLower(err.Message)
	for _, marker := range []string{"certificate", "self signed", "unable to verify", "connection refused", "econnrefused", "unauthorized", "forbidden", "invalid schema", "invalid request", "tool not found", "no primary agents", "agent not found", "no models", "model not found", "rate limit", "free usage limit", "permission denied", "active acp prompt", "internal service failure", "invalid tool", "invalid argument", "context length", "maximum context", "not supported", "bad request", "timed out", "timeout", "fetch failed"} {
		if strings.Contains(msg, marker) {
			code += ", " + marker
			break
		}
	}
	return code + ")"
}
