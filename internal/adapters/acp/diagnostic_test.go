package acp

import (
	"strings"
	"testing"

	sdk "github.com/coder/acp-go-sdk"
)

func TestRPCDiagnosticDoesNotExposeRemoteContent(t *testing.T) {
	got := rpcDiagnostic(&sdk.RequestError{Code: -32603, Message: "invalid schema: secret-value", Data: map[string]any{"errorName": "provider.invalid-request", "response": "private response"}})
	if !strings.Contains(got, "provider.invalid-request") || !strings.Contains(got, "invalid schema") || strings.Contains(got, "secret-value") || strings.Contains(got, "private response") {
		t.Fatalf("unsafe or missing diagnostic: %s", got)
	}
	got = rpcDiagnostic(&sdk.RequestError{Code: -32603, Message: "private prompt", Data: map[string]any{"errorName": "private token"}})
	if got != " (ACP error code -32603)" {
		t.Fatalf("unrecognized remote content disclosed: %s", got)
	}
}
