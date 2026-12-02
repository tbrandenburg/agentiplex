# Essentials: any team working on a contract

A contract is a human-readable, reusable agreement about **what must become true, not the sequence of actions required to achieve it**. Actors organize their own collaboration around outstanding obligations and findings. An objective supplies the task, the contract supplies the agreement, actors supply competence, and the middleware supplies collaboration primitives. Do not turn the contract into a workflow DSL or require a permanent coordinator to relay every step.

This method follows [Syspilot Contract Documents](https://github.com/enthali/syspilot/blob/main/docs/Syspilot%20Contracts/contract-documents.md) and Agentiplex's [actor-owned discussion example](../discussion-team/README.md#actor-owned-contract-direct-handovers).

## Anatomy of a contract

| Element | Fundamental question |
| --- | --- |
| Objective | What do we want to achieve? |
| Ownership | Who must fulfil and accept each obligation? |
| Responsibility | Who must advance the work and maintain the contract now? |
| Obligations | What must become true? |
| Evidence | How do we know it is true? |
| Findings | What remains unresolved or needs correction? |
| Invariants | What must remain true throughout the work? |
| Closure | Under what conditions is the objective fulfilled or blocked? |

A title, version, current status and necessary execution context complement these elements. Approve a reusable template and instantiate it for the objective before starting. Keep the template unchanged. Reject a missing, empty or malformed instance; never invent an approved agreement.

## Principles of collaboration

**Separate ownership from responsibility.** Ownership of an obligation is permanent for the instance; responsibility for advancing the work and maintaining the document is temporary. Each owner judges and accepts their own obligation. Only the currently responsible actor writes the contract. Reopening another owner's stale acceptance is not accepting on their behalf.

**Use a living contract, not just an initial prompt.** The current instance is the authoritative shared working state from the first activation. Read it before acting. Choose the next actor based on outstanding obligations and findings, not a prescribed route. Consultations do not transfer responsibility. Preserve the approved objective, obligations, owners and rules when editing the instance.

**Transfer responsibility directly.** Work from the current revision, verify incoming evidence and applicable invariants, fulfil owned obligations and record findings. Persist the updated contract and next responsibility with a revision check before notifying the receiver once. After a successful transfer, the previous actor must not edit again until responsibility returns. The receiver checks the current revision, active status and responsibility before acting; ignore stale or mismatched notifications.

**Require evidence, not declarations.** A checked obligation is a concrete, inspectable claim, not merely an indication that an actor ran. Independent owners can reject insufficient evidence or defective work and return responsibility directly. When an artifact changes, reopen affected checks and let their owners verify the new artifact. Progress need not be monotonic. Replace superseded evidence and remove resolved findings rather than accumulating a log.

**Define completion and blockers explicitly.** Only the designated closing actor may declare success when all required obligations have current supporting evidence, invariants hold and no unresolved findings remain. If safe progress is impossible, record a concrete blocker and enter the blocked state instead of claiming success. An idle team, a completed delivery or a checked box alone does not demonstrate fulfilment. Independently verify the outcome and contract compliance.

**Separate competence from process.** Keep professional role prompts reusable: teach the actor's competence and generic contract discipline, not the sequence for a particular objective. Put domain-specific obligations and constraints in the contract.

## Separate sources of truth

| Medium | Authoritative content |
| --- | --- |
| Objective | The concrete task |
| Living contract | Current obligations, evidence, findings, status and responsibility |
| Artifacts (e.g. Git) | Actual work products and their versions |
| Middleware | Recorded events, delivery identities and outcomes |
| Role prompts | Professional competence and generic contract discipline |

Optional notes can support consultation. Do not duplicate current responsibility or maintain a manual event log in the contract. Keep evidence concise and refer to inspectable artifacts for detail. Historical reconstruction depends on the observations the runtime actually retains.

## Runtime boundaries

The agreement is cooperative, not an access-control policy or a hard acceptance gate. Revision checks and idempotent notifications reduce accidental conflicts and duplicates; they do not prove authorship, correctness or semantic compliance. A persisted transfer and its notification are separate operations, so failure between them can stall a team. Inspect current state and receipts before recovery; never blindly repeat uncertain side effects.

For the concrete Agentiplex implementation, setup, native commands, state limits, observation and recovery details, see the engineering example's [README](README.md). The launcher is operator convenience, not team logic. For historical experiments and runtime investigations, see [EXPERIMENTS.md](EXPERIMENTS.md).

## Toward a contract marketplace

Publish readable, versioned templates with applicability, required roles, expected evidence, setup and known limits. Include completed instances and independent observations where disclosure is authorized; never publish credentials, private code or logs.

Freeze a contract and role prompts when evaluating it. Use independent runs and retain failures, blockers, intervention, observation gaps, execution time and delivery counts as well as successes. Evaluate actual outcomes and methodological compliance separately. Vary tasks, environments and actors deliberately before calling a contract proven-in-use. A correct solution alone is not a successful contract experiment.

The engineering example illustrates these principles; its [reproducibility and generality results](https://github.com/tbrandenburg/agentiplex/pull/83#issuecomment-7352488513) are evidence for the tested conditions, not proof that each principle is individually necessary or sufficient.
