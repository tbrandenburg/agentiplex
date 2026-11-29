package core

import (
	"strings"
	"testing"
)

func TestAHPRegistryValidation(t *testing.T) {
	const good = "registry:\n  agents:\n    reviewer: {ahp_host: 'ws://127.0.0.1:8787/ahp', ahp_chat: 'ahp-chat:/existing'}\n"
	if _, err := ParseRegistry([]byte(good)); err != nil {
		t.Fatal(err)
	}
	for name, raw := range map[string]string{
		"missing chat": strings.Replace(good, ", ahp_chat: 'ahp-chat:/existing'", "", 1),
		"missing host": strings.Replace(good, "ahp_host: 'ws://127.0.0.1:8787/ahp', ", "", 1),
		"mixed URL": strings.Replace(good, "ahp_chat:", "url: 'http://localhost:9000', ahp_chat:", 1),
		"mixed runtime": strings.Replace(good, "ahp_chat:", "runtime: local, ahp_chat:", 1),
		"mixed cwd": strings.Replace(good, "ahp_chat:", "cwd: /tmp, ahp_chat:", 1),
		"remote plaintext": strings.Replace(good, "127.0.0.1", "example.org", 1),
		"query": strings.Replace(good, "/ahp'", "/ahp?token=secret'", 1),
		"user info": strings.Replace(good, "127.0.0.1", "user:secret@127.0.0.1", 1),
		"not chat": strings.Replace(good, "ahp-chat:", "ahp-session:", 1),
		"plaintext credential": strings.Replace(good, "ahp_chat:", "outbound_token_file: /token, ahp_chat:", 1),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseRegistry([]byte(raw)); err == nil {
				t.Fatal("invalid declaration accepted")
			}
		})
	}
}
