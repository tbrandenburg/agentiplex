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
implementations require equivalent evidence. Persisted chat identities
cannot be retargeted on restart. Remove an idle binding explicitly before
registering a different one. Agentiplex never disposes the host chat.

## Runtime registration

An existing chat can also be bound while the daemon runs, even if no AHP
agent was declared at startup:

```sh
agentiplex register reviewer ahp ws://127.0.0.1:8787/ahp --chat ahp-chat:/existing-reviewer-chat
agentiplex register architect a2a http://127.0.0.1:8001   # or: register architect http://127.0.0.1:8001
```

Grammar: `register ID PROTOCOL BINDING [options]`. The two-argument form
`register ID URL` is shorthand for `a2a` in the same parser. REST:
`POST /api/v1/agents` with `{"id","protocol":"a2a","url"}` or
`{"id","protocol":"ahp","host","chat"}` (`protocol` defaults to `a2a`; url
and host/chat are mutually exclusive). Invalid combinations fail before any
mutation. Registration uses the same operator authorization, canonical
address check, real host/chat resolution and duplicate-ID safeguards as
static declaration. The AHP adapter always exists, but origin allowlist,
bearer credentials and CA are read at startup only; a non-loopback host
needs them preconfigured (no secrets on the command line, no dynamic
credential API) and is otherwise rejected. Delegated MCP registration stays
A2A-only.

On restart every persisted AHP binding, declared or dynamic, is revalidated
(canonical host and chat, capacity key, transport policy) before workers
recover; a failure aborts startup rather than dropping or retargeting
work. This is fail-fast for the whole daemon: a dynamic binding denied by a
tightened `allowed_origins` policy blocks startup. Remedy: restore the origin
policy, or remove the binding with `agents remove` from a daemon that can
still start (resolve its work first). A dynamic binding need not be redeclared. A static declaration is
re-applied if identical and refused if it targets a different chat.
`agents remove` of a dynamic binding persists across restarts (it is not
recreated) and is refused while work or collections reference it.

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
protocol test, real daemon/CLI test, and a fault-injection test against the
same independently running host. A test-only TLS WebSocket relay drops a
real authoritative acceptance echo, holds another across daemon SIGKILL,
and interrupts observation. A separate native operator disposes an accepted
chat to test authoritative loss. The gate checks exact host turn counts,
durable uncertainty, retained references, and same-key retries without
replay. It also checks verified TLS, bearer acceptance, origin isolation,
redirect refusal, and negative certificate/credential cases. The relay is
not a production component or an inference/protocol gateway.

This verifies transport behavior with synthetic credentials, not the native
protected-resource authentication flow of an independently authenticated
host. Generic input requests on a real host remain a separate acceptance gap.
The [mixed-team acceptance](../examples/mixed-team/README.md) verifies
an existing ahpd/Pi chat with its native MCP extension and one distinct
reviewer credential, including real inference and restart recovery.
This does not prove per-chat identity isolation inside a shared host.
Treat CI evidence as authoritative.

## Declared discovery metadata

AHP agents have no native card. Declare an optional `description` and `skills` (`id`, optional `name` defaulting to `id`, optional `tags`) on the registry entry so `discover --skill/--tag`, `agents list/get`, REST and MCP find them:

```yaml
    reviewer: {ahp_host: ws://127.0.0.1:8787/ahp, ahp_chat: ahp-chat:/existing-reviewer-chat, description: "Reviews diffs", skills: [{id: review, name: Review, tags: [go, security]}]}
```

The declaration is stored beside, not over, the adapter-resolved metadata and overlaid on read: refresh, health probes, restart and session load never overwrite it. Editing or removing it (or dropping the agent from the YAML) and restarting only rewrites that stored declaration (removal restores the adapter's description/skills); the native session/chat, capacity key, fingerprint and queued or accepted work are untouched and nothing is replayed. Empty/padded/duplicate skill IDs or tags, blank descriptions, skill IDs/names/tags over 128 characters, descriptions over 1024 characters, unknown fields and any declaration on an A2A (`url`) agent are rejected at startup; A2A cards stay authoritative and the A2A AI Catalog is unchanged.
