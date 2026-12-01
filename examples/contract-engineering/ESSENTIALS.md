# Essentials: any team working on a contract

A contract is a human-readable, reusable agreement about what must become true. An objective supplies the task, a contract supplies obligations and evidence, actors supply competence, and Agentiplex supplies durable collaboration. Do not turn the contract into a workflow DSL or teach a permanent coordinator every step.

This method follows [Syspilot Contract Documents](https://github.com/enthali/syspilot/blob/main/docs/Syspilot%20Contracts/contract-documents.md) and Agentiplex's existing [actor-owned discussion example](../discussion-team/README.md#actor-owned-contract-direct-handovers). Syspilot commits the contract and artifacts before notification; this example uses revision-checked shared Markdown rather than Git for the contract. Neither pattern should be confused with a hard middleware acceptance gate.

## Minimal ingredients

1. **One approved template and one concrete instance.** A title/version, objective, current responsibility/status, fixed owned obligations with evidence fields, necessary context, invariants, findings and closure. Instantiate before work. Keep the template unchanged. Reject missing/empty/malformed contracts; actors must not invent an approved agreement.
2. **One owner per obligation, one temporary writer.** Owners judge and check their own evidence. The currently responsible actor maintains the document. No one accepts another owner's work. Reopening stale checks after a changed artifact is not acceptance.
3. **Short native role prompts.** Teach professional competence and generic contract handling, not the specific workflow. Put process-specific expectations in the Markdown itself. Pass actual system prompts, not Agent Card names as role instructions.
4. **Read, act, record, hand over.** Work from open obligations and findings. Check current responsibility, invariants and relevant evidence on receipt. Copy the actual current Markdown and edit only intended fields, preserve rows/owners/rules, CAS with the observed revision. Choose whoever can advance outstanding work. Persist transfer first, then notify once and return. The old owner must never write after transfer. A receiver must reject stale/mismatched handover notifications. A revision in the message is a useful unambiguous correlation.
5. **Evidence, rejection, rework.** A checked box means a concrete, inspectable claim, not that an actor ran. Independent owners can reject and send work directly back. A changed candidate invalidates affected acceptance; do not confuse progress with monotonic checkbox count.
6. **Closure is not a final nudge.** The contract drives work from the first activation. Close only with current evidence, no unresolved findings and justified acceptance. Verify observed contract progression and actual engineering outcome independently.
7. **Separate sources of truth.** Markdown records current obligations, evidence and responsibility; middleware events/receipts record chronology and delivery identity; Git records artifacts; optional notes record useful consultation. Avoid duplicate progress documents, invented times and unnecessary administrative fields. Observe state-watch values live; ordinary get is not historical replay.

## Runtime essentials

Use one initially idle daemon and fresh storage per independent run. Publish the exact approved instance before sending the sentence objective. Register agents with known role names and verify readiness sequentially when native OpenCode role initialization is involved. Keep explicit absolute workspace paths (do not infer them from Git). Ensure MCP tool availability, provider authentication, actual native role selection and necessary permissions. The launcher is operator convenience, not team logic.

Direct handover uses ordinary asynchronous messages; the first wait is not the final result. CAS and idempotency prevent certain accidental conflicts/replays, but state update and send are separate. A crash in between can stall the team. Inspect receipts and current revision before safe recovery; never blindly re-execute uncertain side effects. Trusted-local mode does not attest authorship; agent prompts are not permissions or semantic proof. Capture gaps, failures and limitations honestly.

## Toward a contract marketplace

Publish readable, versioned Markdown templates with applicability, required roles, expected evidence, setup and known limits. Include actual completed instances and independent observations where disclosure is authorized; never publish credentials, private code or logs. Keep contract revisions and runtime/model changes separate from test results. Report engineering success, methodological compliance, failed/blocked runs, intervention, time and deliveries separately. Freeze a candidate version and test on different repositories, task types, languages and models before calling it proven-in-use. A correct solution alone is not a successful contract experiment.
