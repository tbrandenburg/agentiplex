// Command mixedactor is the deterministic, independently deployed A2A
// architect for the mixed-protocol integration contract. It owns its MCP
// calls; the test observer does not perform collaboration on its behalf.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"iter"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2asrv"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/tbrandenburg/agentiplex/internal/security"
)

const key = "mixed-handover"
const namespace = "mixed"

func deliveryID(caller string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(caller+"\x00"+key)))
}

type bearerTransport struct {
	base          http.RoundTripper
	token, origin string
}

func (b bearerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme+"://"+req.URL.Host != b.origin {
		return nil, errors.New("unexpected MCP origin")
	}
	req = req.Clone(req.Context())
	req.Header.Set("Authorization", "Bearer "+b.token)
	return b.base.RoundTrip(req)
}

func main() {
	port := flag.Int("port", 0, "loopback port")
	endpoint := flag.String("mcp", "", "remote MCP endpoint")
	tokenFile := flag.String("token-file", "", "architect credential file")
	caFile := flag.String("ca-file", "", "test CA")
	liveModel := flag.String("live-model", "", "explicit Kilo free model (empty uses deterministic actor)")
	probe := flag.Bool("probe-acp", false, "isolated OpenCode availability check")
	probeProvider := flag.String("probe-provider", "opencode", "isolated ACP provider: opencode or kilo")
	flag.Parse()
	if *probe {
		limited, err := probeACP(*probeProvider, *liveModel)
		if err != nil {
			log.Fatal(err)
		}
		if limited {
			fmt.Printf("%s initial isolated ACP probe provider.free-limit or provider.rate-limit\n", *probeProvider)
			os.Exit(75)
		}
		fmt.Printf("%s isolated native ACP probe passed\n", *probeProvider)
		return
	}
	if *liveModel != "" && (!strings.HasSuffix(*liveModel, ":free") || strings.ContainsAny(*liveModel, " \t\r\n")) {
		log.Fatal("explicitly free Kilo model required")
	}
	u, err := url.Parse(*endpoint)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || *caFile == "" {
		log.Fatal("verified HTTPS MCP endpoint required")
	}
	token, err := security.ReadToken(*tokenFile)
	if err != nil {
		log.Fatal("cannot read architect credential")
	}
	tlsConfig, err := security.TLSConfig(*caFile)
	if err != nil {
		log.Fatal("cannot configure MCP TLS")
	}
	transport := &http.Transport{TLSClientConfig: tlsConfig}
	defer transport.CloseIdleConnections()
	httpClient := &http.Client{Transport: bearerTransport{transport, token, u.Scheme + "://" + u.Host}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", *port))
	if err != nil {
		log.Fatal(err)
	}
	base := "http://" + listener.Addr().String()
	description := "Deterministic mixed contract architect"
	if *liveModel != "" {
		description = "Real inference mixed contract architect"
	}
	card := &a2a.AgentCard{Name: "architect", Description: description, Version: "0.1.0",
		SupportedInterfaces: []*a2a.AgentInterface{a2a.NewAgentInterface(base+"/invoke", a2a.TransportProtocolJSONRPC)},
		DefaultInputModes:   []string{"text/plain"}, DefaultOutputModes: []string{"text/plain"},
		Skills: []a2a.AgentSkill{{ID: "architecture", Name: "architecture", Description: "Mixed contract architecture", Tags: []string{"architecture"}}}}
	var started, finished atomic.Int32
	executor := a2asrv.AgentExecutorFunc(func(ctx context.Context, ec *a2asrv.ExecutorContext) iter.Seq2[a2a.Event, error] {
		return func(yield func(a2a.Event, error) bool) {
			var prompt string
			if ec.Message != nil {
				for _, part := range ec.Message.Parts {
					if part != nil {
						prompt += part.Text() + " "
					}
				}
			}
			deadline := 25 * time.Second
			if *liveModel != "" {
				deadline = 165 * time.Second
			}
			ctx, cancel := context.WithTimeout(ctx, deadline)
			defer cancel()
			client := mcp.NewClient(&mcp.Implementation{Name: "mixed-architect", Version: "0.1.0"}, nil)
			session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: *endpoint, DisableStandaloneSSE: true, HTTPClient: httpClient}, nil)
			if err != nil {
				yield(nil, errors.New("architect MCP connect failed"))
				return
			}
			defer session.Close()
			call := func(name string, args map[string]any) (json.RawMessage, error) {
				res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
				if err != nil || res == nil || res.IsError {
					return nil, fmt.Errorf("architect MCP %s failed", name)
				}
				return json.Marshal(res.StructuredContent)
			}
			run := func() (string, error) {
				switch strings.TrimSpace(prompt) {
				case "mixed: start architecture":
					if started.Add(1) != 1 {
						return "", errors.New("duplicate architect activation")
					}
					raw, err := call("discover_agents", map[string]any{})
					if err != nil || !strings.Contains(string(raw), "developer") || !strings.Contains(string(raw), "reviewer") {
						return "", errors.New("mixed actors not discovered")
					}
					raw, err = call("put_state", map[string]any{"namespace": namespace, "key": "requirement", "value": "explicit-reset-required", "revision": 0})
					if err != nil || !strings.Contains(string(raw), "explicit-reset-required") {
						return "", errors.New("requirement write failed")
					}
					args := map[string]any{"target": "developer", "text": "mixed: implement requirement", "idempotencyKey": key}
					for i := 0; i < 2; i++ {
						raw, err = call("send_message", args)
						var receipt struct{ ID string }
						if err != nil || json.Unmarshal(raw, &receipt) != nil || receipt.ID != deliveryID("architect") {
							return "", errors.New("wrong caller-scoped architect receipt")
						}
					}
					return "mixed started architect", nil
				case "mixed: conclude architecture":
					if started.Load() != 1 || finished.Add(1) != 1 {
						return "", errors.New("wrong architect turn count")
					}
					raw, err := call("get_state", map[string]any{"namespace": namespace, "key": "verdict"})
					var state struct {
						Namespace, Key, Value string
						Revision              uint64
					}
					if err != nil || json.Unmarshal(raw, &state) != nil || state.Namespace != namespace || state.Key != "verdict" || state.Value != "approved-latched-reset" || state.Revision == 0 {
						return "", errors.New("invalid reviewer verdict")
					}
					// Own receipt is visible; a different authenticated caller's
					// receipt is not. Use actual MCP calls rather than test ACL mocks.
					raw, err = call("get_delivery", map[string]any{"id": deliveryID("architect")})
					if err != nil || !strings.Contains(string(raw), deliveryID("architect")) {
						return "", errors.New("own receipt not visible")
					}
					res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "get_delivery", Arguments: map[string]any{"id": deliveryID("reviewer")}})
					if err != nil || res == nil || !res.IsError {
						return "", errors.New("foreign receipt was not rejected by MCP")
					}
					denial, _ := json.Marshal(res.Content)
					if !strings.Contains(string(denial), "not found") {
						return "", errors.New("foreign receipt rejection was not authoritative")
					}
					return "mixed finished architect", nil
				default:
					return "", errors.New("unexpected architect prompt")
				}
			}
			var answer string
			if *liveModel != "" {
				phase := strings.TrimSpace(prompt)
				switch phase {
				case "mixed: start architecture":
					if started.Add(1) != 1 {
						yield(nil, errors.New("duplicate architect activation"))
						return
					}
				case "mixed: conclude architecture":
					if started.Load() != 1 || finished.Add(1) != 1 {
						yield(nil, errors.New("wrong architect turn count"))
						return
					}
				default:
					yield(nil, errors.New("unexpected architect prompt"))
					return
				}
				available, listErr := session.ListTools(ctx, &mcp.ListToolsParams{})
				if listErr != nil {
					yield(nil, errors.New("architect MCP discovery failed"))
					return
				}
				answer, err = runArchitectModel(ctx, "https://ai-gateway.kilo.ai/api/v1/chat/completions", *liveModel, phase, available.Tools, call)
				if err != nil {
					log.Printf("live architect: %v", err)
				}
			} else {
				answer, err = run()
			}
			if err != nil {
				yield(nil, err)
				return
			}
			yield(a2a.NewMessage(a2a.MessageRoleAgent, a2a.NewTextPart(answer)), nil)
		}
	})
	mux := http.NewServeMux()
	mux.Handle("/invoke", a2asrv.NewJSONRPCHandler(a2asrv.NewHandler(executor)))
	mux.Handle(a2asrv.WellKnownAgentCardPath, a2asrv.NewStaticAgentCardHandler(card))
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(server.Serve(listener))
}
