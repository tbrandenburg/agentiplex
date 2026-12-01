# Reported experiments and design decisions

These are reported manual experiments on the user's separate host, not CI or fresh verification of this example. The exact archived local prompts/logs are not included here. This package reconstructs the methodology from their reported results and introduces **untested v1.0.2** improvements. No claims of authenticated ownership or fully verified methodology.

| Experiment | Task/result | Contract | Duration / deliveries | Limitations |
| --- | --- | --- | --- | --- |
| 1 | [playground #268](https://github.com/tbrandenburg/playground/issues/268), one-file documentation change, candidate 530ff06 | Central coordinator; one final progress summary | 91 s / 5 incl. coordinator | No living checklist; independent pre-implementation baseline absent; review finished before tester |
| 2 | [#269](https://github.com/tbrandenburg/playground/issues/269), farewell API/CLI, candidate 41708c3; 42 tests vs base 37 | v1.0.0, 6 revisions, 5 direct deliveries | 109 s to closure / 5 | Root outside engineering; guessed timestamps; baseline after implementation (contrary to that contract); missing history IDs; no rework needed |
| 3 | [#271](https://github.com/tbrandenburg/playground/issues/271), numbered greeting API/CLI, candidate 11d3c38; 43 tests vs base 37 | v1.0.1, 11 revisions, 9 deliveries, genuine rejection/rework | 200 s from instantiation to closure / 9 | Previous owner edited after transfer, duplicate correction notification, history form wrong; receiving invariant checks not demonstrated |

All three reported correct local solutions, no remote publication and preserved existing checkouts. All three fell short of full methodological compliance. No shared notes were written; notes are optional in the revised method. The tested environment was Agentiplex 0.2.1, gateway 0.10.3, OpenCode 2.4.2 and Claude Sonnet 5.5 via saved GitHub Copilot authentication.

Experiment 3 first had an invalid operator-error attempt on [#270](https://github.com/tbrandenburg/playground/issues/270): a sed failure on the issue-number hash published an empty contract, and the orchestrator invented one. It was preserved and excluded from valid-run counts. The clean #271 attempt used fresh storage and unchanged v1.0.1 prompts/template.

## Observed progression

Experiment 2: 0 → 1 → 5 → 8 → 9 → 10 checked obligations. The orchestrator was active only at the beginning and closure; direct developer/tester/reviewer handovers advanced the Markdown.

Experiment 3: 0 → 1 → 1 → 1 → 5 → 8 → 8 → 6 → 8 → 9 → 10. Reviewer found a real stray empty Python code fence in README and rejected candidate c9c75f0. Developer corrected it in 11d3c38, reopened two stale approvals, tester reverified and reviewer accepted. This is the strongest evidence that open contract obligations can drive autonomous rework without a scheduler. The orchestrator's post-transfer repairs and correction message still violated single-writer discipline.

## What this package changes

- Keep the actor-owned Markdown, direct handovers and independent owners that worked in experiments 2–3. No new middleware mode or JSON contract.
- Absolute root instantiated explicitly, literal safe substitution and nonempty preflight; reject missing/invalid contract rather than invent one.
- Use actual OpenCode 2.4.2 string-model/direct MCP config observed working; start gateways sequentially and wait for cards.
- Preserve existing criteria and edit only relevant lines; CAS transfer ends previous responsibility, with exactly one revision-correlated notification. A stale message is ignored. This is adapted from the existing discussion example, not a mechanically enforced ownership claim.
- One findings section, compact handover history, timestamps/receipts in middleware, not guessed by agents.
- Generic baseline may be verified independently from the immutable base before or after implementation, not test-first unless the contract calls for it. Candidate changes reopen affected verification; report missing evidence.
- Observe state-watch values directly instead of fetching the latest value in response to event metadata; still not a durable history. Receiving checks are agent discipline and may remain unobservable; do not count them as independently verified without evidence.

## Next validation

Freeze v1.0.2 and the exact role prompts, and run in a separate environment across multiple real or representative issues: bug repair, feature, behavior-preserving refactor, docs/API consistency, genuine blocker. Vary repositories/languages and later models, not the contract after each run. Keep independent run storage and evidence. Do not force a rejection just to generate a rework loop. Separate valid runs from setup/operator errors while reporting both.

For each run record: objective and approved template hash/version, versions/model, actual paths and commits, observed revision values, delivery IDs/results and timing, evidence for each owned criterion, violations/recovery, human intervention, final independent engineering checks and settled deliveries. Report passed/failed/not demonstrated/not applicable separately for engineering and methodology. Record no fabricated evidence or retrospectively repaired contract. Count failures as well as successes. This package is a manual example awaiting reproducibility testing, not an established contract.
