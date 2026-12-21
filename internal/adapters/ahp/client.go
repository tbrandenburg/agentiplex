// Package ahp connects to operator-configured existing external AHP chats.
// Each operation uses an independent native connection; the host's snapshots
// and authoritative action echoes, never optimistic state, determine outcomes.
package ahp

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"
	"unicode"

	sdk "github.com/microsoft/agent-host-protocol/clients/go/ahp"
	"github.com/microsoft/agent-host-protocol/clients/go/ahptypes"
	"github.com/microsoft/agent-host-protocol/clients/go/ahpws"
	"github.com/tbrandenburg/agentiplex/internal/adapters/execution"
	"github.com/tbrandenburg/agentiplex/internal/security"
)

var _ execution.Adapter = (*Client)(nil)

type Client struct {
	allowed map[string]bool
	tokens  map[string]string
	tls     *tls.Config
}

// Host URL validation shares the HTTP origin policy; no credentials, query,
// fragment, proxy or redirect. Plaintext is reserved for numeric loopback.
func hostURL(raw string) (string, string, bool, error) {
	scheme, rest, ok := strings.Cut(raw, "://")
	if !ok || (scheme != "ws" && scheme != "wss") {
		return "", "", false, errors.New("expected ws or wss AHP host URL")
	}
	httpScheme := "http"
	if scheme == "wss" {
		httpScheme = "https"
	}
	u, err := security.ParseHTTPURL(httpScheme + "://" + rest)
	if err != nil || u.RawPath != "" || strings.Contains(u.Path, "\\") {
		return "", "", false, errors.New("invalid AHP host URL")
	}
	for _, segment := range strings.Split(u.Path, "/") {
		if segment == "." || segment == ".." {
			return "", "", false, errors.New("AHP host path must be canonical")
		}
	}
	ip, ipErr := netip.ParseAddr(u.Hostname())
	local := ipErr == nil && ip.Unmap().IsLoopback()
	if scheme == "ws" && !local {
		return "", "", false, errors.New("plaintext AHP requires numeric loopback")
	}
	origin := security.HTTPOrigin(u)
	path := u.EscapedPath()
	if path == "" {
		path = "/"
	}
	return scheme + strings.TrimPrefix(origin, httpScheme) + path, origin, local, nil
}

// Address is an opaque persisted pair; the separator is not sent to the host.
// Chat URIs are kept verbatim, not parsed as a web address or normalized.
func Address(host, chat string) (string, error) {
	canonical, _, _, err := hostURL(host)
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(chat, "ahp-chat:") || len(chat) == len("ahp-chat:") ||
		strings.IndexFunc(chat, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return "", errors.New("expected exact ahp-chat URI")
	}
	return canonical + "#" + chat, nil
}

func split(address string) (host, chat, origin string, local bool, err error) {
	host, chat, ok := strings.Cut(address, "#")
	if !ok {
		return "", "", "", false, errors.New("missing AHP chat binding")
	}
	canonical, err := Address(host, chat)
	if err != nil || canonical != address {
		return "", "", "", false, errors.New("invalid canonical AHP chat binding")
	}
	_, origin, local, err = hostURL(host)
	return
}

// New reuses origin-scoped HTTPS credentials and trusted CA configuration.
// AHP provider-resource authentication is distinct and not implemented here.
func New(allowed []string, tokenFiles map[string]string, caFile string) (*Client, error) {
	cfg, err := security.TLSConfig(caFile)
	if err != nil {
		return nil, err
	}
	c := &Client{allowed: map[string]bool{}, tokens: map[string]string{}, tls: cfg}
	for _, raw := range allowed {
		u, err := security.ParseHTTPURL(raw)
		if err != nil || (u.Path != "" && u.Path != "/") || u.RawPath != "" {
			return nil, errors.New("allowed origins must be HTTP(S) origins")
		}
		c.allowed[security.HTTPOrigin(u)] = true
	}
	files, err := security.NormalizeOutboundTokenFiles(tokenFiles)
	if err != nil {
		return nil, err
	}
	for origin, file := range files {
		token, err := security.ReadToken(file)
		if err != nil {
			return nil, err
		}
		c.tokens[origin] = token
	}
	return c, nil
}

func (c *Client) CheckAddress(address string) error {
	_, _, origin, local, err := split(address)
	if err != nil {
		return err
	}
	if !local && (!c.allowed[origin] || c.tokens[origin] == "") {
		return errors.New("non-loopback AHP requires an allowed HTTPS origin and bearer credential")
	}
	return nil
}

func (c *Client) CapacityKey(target string) string {
	_, chat, origin, _, err := split(target)
	if err != nil {
		return ""
	}
	// Paths on one origin may alias a host. Do not let them bypass capacity.
	return origin + "#" + chat
}

func (c *Client) connect(ctx context.Context, address string) (*sdk.Client, string, string, func(), error) {
	if err := c.CheckAddress(address); err != nil {
		return nil, "", "", nil, err
	}
	host, chat, origin, local, _ := split(address)
	// No environment proxy. Pin the destination's address class like the A2A
	// client: a remote allowed name cannot resolve back into loopback.
	d := &net.Dialer{Timeout: 3 * time.Second}
	transport := &http.Transport{
		TLSClientConfig: c.tls.Clone(), TLSHandshakeTimeout: 5 * time.Second,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			name, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", name)
			if err != nil {
				return nil, err
			}
			for _, ip := range ips {
				ip = ip.Unmap()
				if !ip.IsValid() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
					ip.IsUnspecified() || ip.IsMulticast() || local != ip.IsLoopback() {
					continue
				}
				if conn, err := d.DialContext(ctx, network, net.JoinHostPort(ip.String(), port)); err == nil {
					return conn, nil
				}
			}
			return nil, errors.New("AHP endpoint unavailable")
		},
	}
	httpClient := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	header := http.Header{}
	if token := c.tokens[origin]; token != "" && strings.HasPrefix(host, "wss://") {
		header.Set("Authorization", "Bearer "+token)
	}
	wire, err := ahpws.Connect(ctx, host, ahpws.DialOptions{HTTPClient: httpClient, HTTPHeader: header})
	if err != nil {
		transport.CloseIdleConnections()
		return nil, "", "", nil, errors.New("AHP WebSocket connection failed")
	}
	client, err := sdk.Connect(ctx, wire, sdk.DefaultConfig())
	if err != nil {
		_ = wire.Close(ctx)
		transport.CloseIdleConnections()
		return nil, "", "", nil, errors.New("AHP SDK connection failed")
	}
	closeClient := func() {
		stop, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = client.Shutdown(stop)
		transport.CloseIdleConnections()
	}
	clientID := "agentiplex-" + rand.Text()
	init, err := client.Initialize(ctx, clientID, []string{"1.0.0"}, nil)
	if err != nil || init == nil || init.ProtocolVersion != "1.0.0" {
		closeClient()
		return nil, "", "", nil, errors.New("AHP 1.0.0 negotiation failed")
	}
	return client, chat, clientID, closeClient, nil
}

func snapshot(ctx context.Context, client *sdk.Client, chat string) (*ahptypes.Snapshot, *sdk.Subscription, error) {
	res, sub, err := client.Subscribe(ctx, chat)
	if err != nil {
		var rpc *sdk.RPCError
		if errors.As(err, &rpc) {
			if rpc.Code == ahptypes.ErrorCodeNotFound || rpc.Code == ahptypes.ErrorCodeSessionNotFound {
				return nil, nil, execution.ErrLost
			}
			return nil, nil, fmt.Errorf("AHP chat subscription failed (RPC code %d)", rpc.Code)
		}
		return nil, nil, errors.New("AHP chat subscription unavailable")
	}
	if res == nil || res.Snapshot == nil || res.Snapshot.Resource != chat ||
		res.Snapshot.State.Chat == nil || res.Snapshot.State.Chat.Resource != chat {
		return nil, nil, errors.New("invalid AHP chat snapshot")
	}
	return res.Snapshot, sub, nil
}

func writable(state *ahptypes.ChatState) bool {
	return state.Interactivity == nil || *state.Interactivity == ahptypes.ChatInteractivityFull
}

func (c *Client) ResolveAgent(ctx context.Context, address string) (execution.AgentInfo, error) {
	client, chat, _, closeClient, err := c.connect(ctx, address)
	if err != nil {
		return execution.AgentInfo{}, err
	}
	defer closeClient()
	snap, _, err := snapshot(ctx, client, chat)
	if err != nil {
		return execution.AgentInfo{}, err
	}
	state := snap.State.Chat
	if !writable(state) {
		return execution.AgentInfo{}, errors.New("AHP chat is not interactive")
	}
	name := state.Title
	if name == "" {
		name = chat
	}
	return execution.AgentInfo{Address: address, Target: address,
		Metadata: execution.Metadata{Name: name, Description: "Existing external AHP chat"}}, nil
}

func (c *Client) Submit(ctx context.Context, req execution.Request) (*execution.Result, error) {
	client, chat, clientID, closeClient, err := c.connect(ctx, req.Target)
	if err != nil {
		return nil, err
	}
	defer closeClient()
	snap, sub, err := snapshot(ctx, client, chat)
	if err != nil {
		return nil, err
	}
	// No steering, queueing or cancellation of another client's work.
	if !writable(snap.State.Chat) || snap.State.Chat.ActiveTurn != nil || len(snap.State.Chat.QueuedMessages) != 0 || snap.State.Chat.SteeringMessage != nil {
		return &execution.Result{State: "failed", Detail: "AHP chat unavailable for a new turn; no turn submitted"}, nil
	}
	// Delivery IDs can be reused after retention. Keep native execution IDs
	// distinct; the worker persists this exact reference after acceptance.
	turnID := req.ID + "-" + rand.Text()
	action := &ahptypes.ChatTurnStartedAction{
		Type: ahptypes.ActionTypeChatTurnStarted, TurnId: turnID, StartedAt: time.Now().UTC().Format(time.RFC3339Nano),
		Message: ahptypes.Message{Text: req.Text, Origin: ahptypes.MessageOrigin{Kind: ahptypes.MessageKindUser}},
	}
	handle, err := client.Dispatch(ctx, chat, ahptypes.StateAction{Value: action})
	if err != nil {
		return nil, errors.New("AHP turn submission outcome unknown")
	}
	// A notification write is NOT acceptance. Only an authoritative correlated
	// echo may establish acceptance or definite rejection. If the SDK drops
	// events or the connection closes, the durable worker marks uncertainty.
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-client.Done():
			return nil, errors.New("AHP disconnected before acceptance")
		case event, open := <-sub.Events():
			if !open {
				return nil, errors.New("AHP subscription closed before acceptance")
			}
			e, ok := event.(sdk.SubscriptionEventAction)
			if !ok || e.Envelope.Channel != chat || e.Envelope.ServerSeq <= snap.FromSeq ||
				e.Envelope.Origin == nil || e.Envelope.Origin.ClientId != clientID ||
				e.Envelope.Origin.ClientSeq != handle.ClientSeq {
				continue
			}
			started, ok := e.Envelope.Action.Value.(*ahptypes.ChatTurnStartedAction)
			if !ok || started.TurnId != turnID || started.Message.Text != req.Text {
				return nil, errors.New("AHP acceptance correlation mismatch")
			}
			if e.Envelope.RejectionReason != nil {
				return &execution.Result{State: "failed", Detail: "AHP host rejected turn start; no turn accepted"}, nil
			}
			return &execution.Result{ID: turnID, ContextID: chat, State: "accepted",
				Detail: "AHP turn accepted", Observed: true}, nil
		}
	}
}

// Observe opens a fresh native connection rather than restoring disposable
// client state. The authoritative snapshot (including history) is the source
// of truth. No dispatchAction, prompt, approval, resume or cancellation.
func (c *Client) Observe(ctx context.Context, ref execution.Ref) (*execution.Result, error) {
	if ref.ID == "" {
		return nil, execution.ErrLost
	}
	client, chat, _, closeClient, err := c.connect(ctx, ref.Target)
	if err != nil {
		return nil, err
	}
	defer closeClient()
	seen := map[string]bool{}
	for {
		snap, _, err := snapshot(ctx, client, chat)
		if err != nil {
			return nil, err
		}
		state := snap.State.Chat
		if state.ActiveTurn != nil && state.ActiveTurn.Id == ref.ID {
			turn := state.ActiveTurn
			return result(ref.ID, chat, "accepted", activeDetail(turn.ResponseParts), turn)
		}
		for _, turn := range state.Turns {
			if turn.Id != ref.ID {
				continue
			}
			switch turn.State {
			case ahptypes.TurnStateComplete:
				return result(ref.ID, chat, "completed", "", turn)
			case ahptypes.TurnStateError, ahptypes.TurnStateCancelled:
				return result(ref.ID, chat, "failed", "AHP turn "+string(turn.State), turn)
			default:
				return nil, errors.New("unrecognized AHP terminal turn state")
			}
		}
		if state.TurnsNextCursor == nil {
			return nil, execution.ErrLost
		}
		cursor := *state.TurnsNextCursor
		if cursor == "" || seen[cursor] {
			return nil, errors.New("AHP history pagination did not advance")
		}
		seen[cursor] = true
		if err := client.Request(ctx, "fetchTurns", ahptypes.FetchTurnsParams{Channel: chat, Cursor: &cursor}, nil); err != nil {
			return nil, errors.New("AHP history observation unavailable")
		}
		if err := client.Unsubscribe(ctx, chat); err != nil {
			return nil, errors.New("AHP history resubscription unavailable")
		}
	}
}

func result(id, chat, state, detail string, native any) (*execution.Result, error) {
	raw, err := json.Marshal(native)
	if err != nil {
		return nil, err
	}
	return &execution.Result{ID: id, ContextID: chat, State: state, Detail: detail, Native: raw, Observed: true}, nil
}

func activeDetail(parts []ahptypes.ResponsePart) string {
	for _, part := range parts {
		switch p := part.Value.(type) {
		case *ahptypes.InputRequestResponsePart:
			if p.Response == nil {
				return "AHP input required; operator intervention at host; monitoring continues"
			}
		case *ahptypes.ToolCallResponsePart:
			switch p.ToolCall.Value.(type) {
			case *ahptypes.ToolCallPendingConfirmationState, *ahptypes.ToolCallPendingResultConfirmationState:
				return "AHP permission required; operator intervention at host; monitoring continues"
			case *ahptypes.ToolCallAuthRequiredState:
				return "AHP tool authentication required; operator intervention at host; monitoring continues"
			}
		}
	}
	return "AHP turn active"
}
