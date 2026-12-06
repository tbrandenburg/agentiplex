# Persistence architecture decision

Produce a concise decision for a synthetic read-heavy service that needs
read-your-writes consistency. No external research or repository changes.

## Acceptance checklist
- Compare event sourcing and a transactional relational database.
- Explain the consistency trade-offs.
- Explain failure recovery.
- Obtain independent critical review and address every blocking finding.
- Return the recommendation with the actual expert and critic delivery IDs.

## Evidence identity
For every draftDelivery and reviewDelivery, copy the exact top-level `id` from
`agentiplex_ask` after `done: true` and `state: completed`. This is the Agentiplex
delivery receipt ID, not the nested `result` task/context/message ID or the
idempotency key. Before persisting each checkpoint, look up both receipt IDs
with `agentiplex_get_delivery` and verify their respective expert/critic targets,
completed state and nonempty results. Retain the original receipt IDs across
activations; never reconstruct IDs from worker text. If evidence is missing,
report the blocker instead of inventing or substituting an ID.

## Demonstration checkpoint
The first activation intentionally produces an incomplete draft: ask the expert
for a recommendation and alternatives without failure recovery, then ask the
critic to assess it against the entire acceptance checklist. The critic must
identify the missing recovery analysis. Record the observed incomplete result,
then return from this activation without resolving the request. This is a
synthetic demonstration of an intermediate checkpoint, not a workflow rule
imposed by the middleware.

Use shared state namespace discussion-contract for this example. Create key
baseline (revision zero) as a JSON document with draftDelivery, reviewDelivery,
and finding (the critic's actual missing-recovery finding). Begin finding with
"Missing failure recovery:" followed by the critic's actual finding. Read the
baseline back before returning from the first activation. Do not change this
checkpoint after recording it. On subsequent activations read it, obtain a
revised expert analysis and independent critic review; if the critic identifies
remaining blockers, continue correcting them within the execution budget.
After the actual critic accepts, create key final (revision zero) using a
JSON object serialized as the state value (not Markdown, a code fence, or a
JSON-encoded string). Use exactly these fields and JSON types:

```json
{"draftDelivery":"<actual revised expert delivery ID>","reviewDelivery":"<actual accepting critic delivery ID>","recommendation":"<actual recommendation>. Failure recovery: <concrete recovery analysis for both alternatives>","accepted":true}
```

Replace the placeholders with actual evidence; escape quotes and newlines in
strings using JSON serialization. Read back discussion-contract/final and
verify the stored value is a JSON object with the two actual distinct delivery
IDs, boolean accepted, and a recommendation containing an explicit "Failure
recovery:" section with the actual reviewed recovery analysis. The literal word
"recovery" must be present in both baseline.finding and final.recommendation;
synonyms alone are not sufficient for this demonstration's evidence check. If the stored evidence
is incorrect, correct it with the observed revision before resolving, or report
blocked if it cannot be verified. Use distinct stable keys for new delegations.
Resolve the request only after the verified final checkpoint is persisted.
