package ahp

import (
	"testing"

	"github.com/microsoft/agent-host-protocol/clients/go/ahptypes"
)

func TestAddressAndCapacity(t *testing.T) {
	c, err := New(nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	a, err := Address("ws://127.0.0.1:08787/ahp", "ahp-chat:/One")
	if err != nil {
		t.Fatal(err)
	}
	b, err := Address("ws://127.0.0.1:8787/other", "ahp-chat:/One")
	if err != nil {
		t.Fatal(err)
	}
	if a != "ws://127.0.0.1:8787/ahp#ahp-chat:/One" || c.CapacityKey(a) != c.CapacityKey(b) {
		t.Fatal("host origin alias can bypass capacity")
	}
	other, err := Address("ws://127.0.0.1:8787/ahp", "ahp-chat:/one")
	if err != nil || c.CapacityKey(other) == c.CapacityKey(a) {
		t.Fatal("opaque native chat identity normalized")
	}
	for _, h := range []string{"ws://example.org/ahp", "ws://localhost/ahp", "ws://user:secret@127.0.0.1/ahp", "wss://example.org/ahp?token=secret", "wss://example.org/ahp#fragment", "wss://example.org/x/../ahp"} {
		if _, err := Address(h, "ahp-chat:/one"); err == nil {
			t.Errorf("accepted invalid host %s", h)
		}
	}
	remote, err := Address("wss://example.org/ahp", "ahp-chat:/one")
	if err != nil {
		t.Fatal(err)
	}
	if c.CheckAddress(remote) == nil {
		t.Fatal("unapproved remote host accepted")
	}
}

func TestActiveInterventionDetails(t *testing.T) {
	for _, tc := range []struct {
		part ahptypes.ResponsePart
		want string
	}{
		{ahptypes.ResponsePart{Value: &ahptypes.InputRequestResponsePart{}}, "AHP input required; operator intervention at host; monitoring continues"},
		{ahptypes.ResponsePart{Value: &ahptypes.ToolCallResponsePart{ToolCall: ahptypes.ToolCallState{Value: &ahptypes.ToolCallPendingConfirmationState{}}}}, "AHP permission required; operator intervention at host; monitoring continues"},
		{ahptypes.ResponsePart{Value: &ahptypes.ToolCallResponsePart{ToolCall: ahptypes.ToolCallState{Value: &ahptypes.ToolCallAuthRequiredState{}}}}, "AHP tool authentication required; operator intervention at host; monitoring continues"},
	} {
		if got := activeDetail([]ahptypes.ResponsePart{tc.part}); got != tc.want {
			t.Fatalf("intervention: got %q want %q", got, tc.want)
		}
	}
}
