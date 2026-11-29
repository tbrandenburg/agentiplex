# Native AHP external chats

Agentiplex can bind existing AHP 1.0.0 chats without creating or managing
their host, session, or chat. Configure the exact chat URI supplied by the
operator's native host. Example for the trusted loopback interoperability host:

```yaml
registry:
  agents:
    reviewer:
      ahp_host: ws://127.0.0.1:8787/ahp
      ahp_chat: ahp-chat:/existing-reviewer-chat
    expert:
      ahp_host: ws://127.0.0.1:8787/ahp
      ahp_chat: ahp-chat:/existing-expert-chat
```

This is mutually exclusive with A2A url and managed ACP runtime/cwd.
Configure inbound Agentiplex token_file separately when using secure mode.
For non-loopback hosts, use wss, add the corresponding HTTPS origin to
delivery.allowed_origins, and supply its bearer token through
outbound_token_file (or the existing delivery.token_files mapping).
delivery.ca_file can extend trusted roots. No credentials in URLs. No
redirects or environment proxies. The bearer is a transport credential,
not AHP provider-resource authentication or an MCP actor identity. The
upstream sample is loopback-only for acceptance purposes; native protected
resource authentication against a real host remains to be demonstrated.

Use one canonical host origin for each actual host; distinct DNS aliases
cannot be identified reliably as one host. The capacity key uses the
canonical origin and exact chat URI (even endpoint path aliases share it).
This host demonstrated simultaneous independent chats in PR4a; other host
implementations require equivalent evidence. Static persisted chat identities
cannot be retargeted or omitted on restart. Remove an idle binding explicitly
before registering a different one. Agentiplex never disposes the host chat.

Existing CLI:

```sh
agentiplex agents list
agentiplex send reviewer "Review this proposal" --wait
```

The durable worker records intent before dispatch. Native turn acceptance
requires the authoritative host echo correlated by channel, client ID,
sequence and native turn ID. A known busy host chat or definite rejection
is an explicit failure, never queued or steered by Agentiplex at the host.
A missing echo or uncertain send is not replayed. After acceptance, the
exact turn ID and chat URI are durable; each observation attaches to fresh
authoritative state without sending a new turn. Input, permission and tool
authentication interventions keep accepted capacity and require a native
operator. No automatic approval, resume, cancellation or turn replay.

The permanent Examples / Live / Native AHP workflow runs the upstream
deterministic host protocol test and real Agentiplex daemon/CLI test.
Authentication against an independent protected host, generic input requests
on a real host, and mixed-protocol authenticated MCP collaboration are not
claimed by the initial daemon test. Treat CI evidence as authoritative.
