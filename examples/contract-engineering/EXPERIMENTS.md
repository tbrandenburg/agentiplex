# Reported experiments and design decisions

These are reported manual experiments on the operator's separate host, not CI results. The exact archived local prompts/logs are not included here. This package reconstructs the methodology from experiments 1–3; v1.0.2 later passed one [reported end-to-end smoke test](https://github.com/tbrandenburg/agentiplex/pull/83#issuecomment-7319184590) at commit `f903c4b` (experiment 4), then a 15-run campaign (experiment 5) and v1.0.3 a 10-run campaign (experiment 6). No claims of authenticated ownership, fully verified methodology or proven-in-use status.

| Experiment | Task/result | Contract | Duration / deliveries | Limitations |
| --- | --- | --- | --- | --- |
| 1 | [playground #268](https://github.com/tbrandenburg/playground/issues/268), one-file documentation change, candidate 530ff06 | Central coordinator; one final progress summary | 91 s / 5 incl. coordinator | No living checklist; independent pre-implementation baseline absent; review finished before tester |
| 2 | [#269](https://github.com/tbrandenburg/playground/issues/269), farewell API/CLI, candidate 41708c3; 42 tests vs base 37 | v1.0.0, 6 revisions, 1 operator send + 4 direct handovers | 109 s to closure / 5 | Root outside engineering; guessed timestamps; baseline after implementation (contrary to that contract); missing history IDs; no rework needed |
| 3 | [#271](https://github.com/tbrandenburg/playground/issues/271), numbered greeting API/CLI, candidate 11d3c38; 43 tests vs base 37 | v1.0.1, 11 revisions, 1 operator send + 7 transfers + 1 correction message, genuine rejection/rework | 200 s from instantiation to closure / 9 | Previous owner edited after transfer, duplicate correction notification, history form wrong; receiving invariant checks not demonstrated |

The three initial experiments reported correct local solutions, no remote publication and preserved existing checkouts. All three fell short of full methodological compliance. No shared notes were written; notes are optional in the revised method. The tested environment was Agentiplex 0.2.1, gateway 0.10.3, OpenCode 2.4.2 and Claude Sonnet 5.5 via saved GitHub Copilot authentication.

Experiment 3 first had an invalid operator-error attempt on [#270](https://github.com/tbrandenburg/playground/issues/270): a sed failure on the issue-number hash published an empty contract. The orchestrator rebuilt it from the unmodified local `team/contract.md`, supplied the objective and correct absolute root itself, and closed in about two minutes with a correct local candidate `cdceeb5`, 45 passing tests and all deliveries completed. This was an engineering success but an invalid contract experiment because the objective and root were not supplied in an operator-instantiated contract. It was preserved and excluded from valid-run counts. The new stop-on-missing-contract rule is a design decision, not a behavior demonstrated in that run. The clean #271 attempt used fresh storage and unchanged v1.0.1 prompts/template.

## Experiment 4: v1.0.2 launcher smoke test

Source: [operator's PR #83 smoke-test report](https://github.com/tbrandenburg/agentiplex/pull/83#issuecomment-7319184590). Tested the unmodified launcher at `f903c4b` on [playground #272](https://github.com/tbrandenburg/playground/issues/272), a small Python feature (`greet_reversed()` and `--greet-reversed`).

| Observation | Reported result |
| --- | --- |
| Startup | Daemon and four sequential gateways ready, registered; contract published at revision 1 |
| Native CLI | Printed state-watch, event-follow and objective-send commands worked as written |
| Contract | Six revisions, closed in about 2 min 15 s; four handover rows appended in order |
| Deliveries | Five settled: one operator send, four direct handovers |
| Candidate | `40ca92c`, one local commit, clean worktree, 44 passing tests (`unittest discover`) |
| Workspace and publication | Clone and worktree beneath explicit root; no remote branch |
| Final contract size | 8.2 KB (below 16 KiB limit) |
| State watch | All six revisions captured in this run |
| Rejection/rework | Not exercised |

The first invocation was wrapped in `timeout 600 bash up.sh … | tail`; gateways stopped when that shell call ended. A direct invocation remained running across calls. Root cause unknown; the README now recommends a direct invocation. Keep the run directory despite the generic shutdown helper's deletion suggestion.

This is one successful launcher smoke test and reported engineering result, not a complete methodological audit. It uses one model and one small task; neither rejection/rework under v1.0.2 nor state-watch completeness across runs is established. The prior rework result applies to v1.0.1. After this smoke test, the launcher was refactored for readability to spell out the four native gateway starts and registrations instead of hiding them in a parameterized helper. The same role files, config, ports, launch order, readiness checks, registration and publication are intended; the refactored launcher was exercised by the later campaigns (experiments 5 and 6). Do not treat the smoke test as evidence of all contract rules, rejection of missing contracts, or cross-environment reproducibility.

## Experiment 5: v1.0.2 campaign, playground #268-#272 (3 runs each)

Source: [campaign report on PR #83](https://github.com/tbrandenburg/agentiplex/pull/83). Frozen v1.0.2 contract, roles and launcher at `127057f`, gateway 0.10.4, OpenCode 2.4.2, `github-copilot/claude-sonnet-5.5`, one fresh workspace per run, no intervention. **13 of 15 runs closed with a correct candidate; 2 of 15 stalled (both #272).** Closed runs took 80-108 s from submission, with 6 revisions and 5 deliveries each, and no rework. In both stalls the receiver refused the handover because the manually maintained Handover-history row was missing or in the wrong table, although revision, Status and responsibility were correct (2 of 55 transfers); no actor held the baton and every delivery had settled. The v1.0.2 results remain valid for v1.0.2 only.

## Experiment 6: v1.0.3 (no handover history), playground #272, 10 runs

Source: [report on PR #83](https://github.com/tbrandenburg/agentiplex/pull/83). The investigation found the history row to be a second copy of Current responsibility. v1.0.3 removes the table and its maintenance and validation rules; revision checking, responsibility, ownership, CAS, idempotency and direct notifications are unchanged. Same environment as experiment 5, 10 fresh workspaces.

| Measure | v1.0.2 #272 (3 runs) | v1.0.3 #272 (10 runs) |
| --- | --- | --- |
| Closed with correct candidate | 1 of 3 | 10 of 10 |
| Receiver refusals | 2 | 0 |
| Independent acceptance checks and tests | pass (stalled candidate also correct) | pass 10 of 10 (43-45 tests, base 37) |
| Time to closure | 99 s (one run) | 93-124 s, 6 revisions and 5 deliveries in 9 runs |
| Natural rework | none | 1 run (8 revisions, 7 deliveries): see below |

In one run the tester's first state write failed and its re-applied write lost the evidence edits. The reviewer noticed that C4, C7 and C9 were unchecked, recorded a finding, withheld C8 and handed back to the tester, who recorded the evidence; the reviewer then accepted. This is the finding-and-return behaviour the contract describes. It was not a code rejection. Ten runs on one issue, one model and one day do not establish a rate: a clean 10 of 10 only bounds the success rate at about 74% or more (95%, one-sided), and the difference to the v1.0.2 all-issue rate (13 of 15) is not statistically significant. Rework after a genuine code rejection is still not demonstrated.

## Observed progression

Experiment 2: 0 → 1 → 5 → 8 → 9 → 10 checked obligations. The orchestrator was active only at the beginning and closure; direct developer/tester/reviewer handovers advanced the Markdown.

Experiment 3: 0 → 1 → 1 → 1 → 5 → 8 → 8 → 6 → 8 → 9 → 10. Reviewer found a real stray empty Python code fence in README and rejected candidate c9c75f0. Developer corrected it in 11d3c38, reopened two stale approvals, tester reverified and reviewer accepted. This is the strongest evidence that open contract obligations can drive autonomous rework without a scheduler. The orchestrator's post-transfer repairs and correction message still violated single-writer discipline.

## What this package changes

v1.0.3 (after experiment 5) removes the Handover-history table and its rules; the bullets below describe the design up to v1.0.2.

- Keep the actor-owned Markdown, direct handovers and independent owners that worked in experiments 2–3. No new middleware mode or JSON contract.
- Absolute root instantiated explicitly, literal safe substitution and nonempty preflight; reject missing/invalid contract rather than reconstruct an unapproved instance.
- Use actual OpenCode 2.4.2 string-model/direct MCP config observed working; start gateways sequentially and wait for cards.
- Preserve existing criteria and edit only relevant lines; CAS transfer ends previous responsibility, with exactly one revision-correlated notification. A stale message is ignored. This is adapted from the existing discussion example, not a mechanically enforced ownership claim.
- One findings section, compact handover history (append at the bottom of the correct table), timestamps/receipts in middleware, not guessed by agents. Render header/workspace fields on separate lines.
- Bound current evidence rather than accumulate stale results: the instantiated v1.0.1 contract was 6.9 KB and grew to 11.2 KB at revision 11 with one rework loop (experiment 2 final: 9.7 KB). The state limit is 16 KiB; the new guideline is about 300 characters per Evidence cell and replacement of superseded evidence with a concise reopening note. This follows Syspilot's state-not-event-log principle.
- Generic baseline may be verified independently from the immutable base before or after implementation, not test-first unless the contract calls for it. Candidate changes reopen affected verification; report missing evidence.
- Experiments 2 and 3 observed `events --follow --after 0` and fetched state immediately after update events. The observer could miss intervening revisions. State-watch capture observes values directly and captured all six revisions of the v1.0.2 #272 smoke test. General completeness remains unestablished; it is not a durable history. Receiving checks are agent discipline and may remain unobservable; do not count them as independently verified without evidence.
- Delivery IDs repeated across the independent experiment 2, 3 and #270 daemons for the same handover keys. Correlate revisions and receipts within the run's own storage/events only; never use the ID alone across runs. Reusing storage can reattach to prior work or conflict.

## Next validation

Freeze v1.0.3 and the exact role prompts, and run in a separate environment across multiple real or representative issues: bug repair, feature, behavior-preserving refactor, docs/API consistency, genuine blocker. Vary repositories/languages and later models, not the contract after each run. Keep independent run storage and evidence. Do not force a rejection just to generate a rework loop. Separate valid runs from setup/operator errors while reporting both.

For each run record: objective and approved template hash/version, versions/model, actual paths and commits, observed revision values, delivery IDs/results and timing, evidence for each owned criterion, violations/recovery, human intervention, final independent engineering checks and settled deliveries. Report passed/failed/not demonstrated/not applicable separately for engineering and methodology. Record no fabricated evidence or retrospectively repaired contract. Count failures as well as successes. Status: v1.0.2 was run 15 times and v1.0.3 10 times (experiments 5 and 6) on small Python issues in one repository with one model. This package is a manually tested example; generality across task types, repositories, languages and models is not established, and it is not an established contract.

## Stability investigation follow-up

The [SA3 configuration report](https://github.com/tbrandenburg/agentiplex/pull/83#issuecomment-7321669188) verified the local workspace model/MCP file with ordinary OpenCode and a single inherited standalone-role gateway; it did not reproduce the earlier schema failure. The [SA2 lifecycle report](https://github.com/tbrandenburg/agentiplex/pull/83#issuecomment-7321668282) did not reproduce the pipeline-related shutdown. [SA4](https://github.com/tbrandenburg/agentiplex/pull/83#issuecomment-7321670327) distinguished broker/card readiness from provider and MCP usability. The example now uses the native workspace file, retains operator-owned config, and documents the actual readiness and lifecycle boundaries. The complete four-agent runs of experiments 5 and 6 later used the revised config/tool guidance and launcher. No change to the Markdown contract or collaboration primitives.

## Repeatability quickstart

The next launcher revision uses gateway v0.10.4, the native workspace file, and starts passive native state/event observers before printing the explicit submission command. It saves the exact objective, initial state receipt, input fingerprints and an operator report template. It does not submit work, decide closure, reconnect observers or change the contract/role protocol. Use a fresh parent for each independent run. These are preparation and evidence-capture improvements; their four-agent real runs are reported in experiments 5 and 6. The state-watch stream may expire before closure; report any gaps.
