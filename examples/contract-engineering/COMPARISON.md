# Repeat-run comparison: free vs contract-driven collaboration

A small, manual, bounded procedure to compare two configurations of the
[repository team](../repository-team/README.md) on the synthetic Clamp fixture. It reuses the
existing live harness (`tests/examples`, `-live` flag) and native commands; it adds no launcher, orchestration or
core feature. Results are exploratory evidence, not proof of better coordination. The deterministic
[aggregation helper tests](../../tests/examples/runsummary_test.go) validate only the table logic, not live collaboration.

| | A: free collaboration | B: actor-owned contract |
| --- | --- | --- |
| Scenario | `-live defect` (ordinary objective, no contract) | `-live contract` (`CONTRACT_MODE`, [objective.contract.md](../repository-team/objective.contract.md) + [contract.json](../repository-team/contract.json)) |
| Fixture, team, model, access, budget | identical (same harness, same `-seconds`, same selected provider) | identical |
| Independent verification | harness checks the actual workspace patch | same, plus contract evidence and delivery checks |

## Safety

Both conditions start full-access `developer`/`tester` agents. Run only in a **disposable** VM/container/user with
minimal credentials, synthetic code and free ports 19080-19085 (check `ss -ltn`; one run at a time). The harness
creates a fresh private run directory per attempt. The gateway requires policy files whose ancestor directories are not
group/world-writable; use a private checkout copy if yours is. The harness never publishes anything; inspect
and delete retained run directories (they may contain logs). No setting or permission is weakened.

## Procedure

1. Install the [common tools](../README.md#setup) and `make dashboard-assets`. Select the provider once with
   `bash tests/mixedactor/free-provider.sh select` (see [CI](../../docs/CI.md)); exit 75 means unavailable:
   record that as `unavailable`, not as success.
2. At least 3 attempts per condition, interleaved (A1 B1 A2 B2 A3 B3), each in a fresh process and directory, with
   an explicit outer timeout. Run every planned attempt; no selective reruns or discards.
   ```sh
   go test -count=1 -v -timeout 45m ./tests/examples -run '^TestLiveTeam$' -args -live defect   -seconds 1200   # A
   go test -count=1 -v -timeout 45m ./tests/examples -run '^TestLiveTeam$' -args -live contract -seconds 1200   # B
   ```
   Use the isolated environment and `AGENTIPLEX_LIVE_ACP_MODEL_CONFIG` exactly as the
   [workflow](../../.github/workflows/repository-team-live.yaml) does.
3. Write one JSON file per attempt into a results directory (`A1.json`, `B1.json`, ...):
   ```json
   {"condition":"A","attempt":1,"state":"successful","engineering":"passed","compliance":"not-applicable",
    "elapsed_seconds":412,"deliveries":6,"provider":"kilo","evidence":"path/to/A1.log","note":""}
   ```
   - `state`: `successful`, `failed`, `blocked` (e.g. provider quota), `timed-out` or `unavailable`.
   - `engineering`: independently verified outcome (`passed`, `failed`, `not-demonstrated`): in the live test, the
     harness's own check of the actual patch, never an agent's claim.
   - `compliance` (B only): `passed`, `failed`, `not-demonstrated`, `not-applicable`; the harness checks owner evidence
     and delivery states, kept separate from the engineering outcome.
   - `elapsed_seconds` is wall-clock for the whole attempt including startup. `deliveries` and others are optional;
     record only what exists (no cost or token figures unless the provider reports them).
4. Summarize: `go run ./tests/examples/runsummary RESULTS_DIR`. A run reported `successful` without
   `engineering: passed` and a retained `evidence` path is shown as `not-verified`; unknown states too.
5. Also review the retained run directories for concrete failure modes (idle agents, repetitive messages without verified
   progress, premature closure) and report them as evidence versus hypotheses, with operator interventions.

## Limitations

Few attempts, one fixture, one free model that may fall back or be rate limited, no statistical significance, and
elapsed time is affected by provider latency. A failed or unavailable attempt is a result, not a rerun trigger.
Skipped or unavailable inference is NOT VERIFIED.

## Exploratory result, 2026-12-21 (not proof)

Three interleaved attempts per condition, one at a time, on the synthetic Clamp fixture. OpenCode 2.4.1, gateway 0.10.6,
Bun 1.4.4, free provider `kilo` (`nemotron`) chosen once by the free-provider probe (OpenCode `big-pickle` reported a
free-limit/rate-limit at selection). Run from a private copy of this branch's tree; the harness `-live defect` / `-live contract`.
An earlier start of the same campaign was discarded as a setup error (gateway rejected group-writable policy ancestors
before any task was submitted); no attempt of this table was rerun or dropped.

| Condition | Runs | Successful | Failed | Blocked | Timed out | Unavailable | NOT VERIFIED | Contract compliance passed |
|---|---|---|---|---|---|---|---|---|
| A | 3 | 1 | 0 | 2 | 0 | 0 | 0 | n/a |
| B | 3 | 1 | 0 | 2 | 0 | 0 | 0 | 1/3 |

| Run | Status | Engineering | Compliance | Elapsed s | Deliveries |
|---|---|---|---|---|---|
| A1 | successful | passed | not-applicable | 389 | 4 |
| A2 | blocked | not-demonstrated | not-applicable | 283 | 0 |
| A3 | blocked | not-demonstrated | not-applicable | 88 | 0 |
| B1 | successful | passed | passed | 737 | n/a |
| B2 | blocked | not-demonstrated | not-demonstrated | 86 | n/a |
| B3 | blocked | not-demonstrated | not-demonstrated | 87 | n/a |

The four blocked attempts each show a `pm` gateway exit with `provider.rate-limit` mid-collaboration (accepted work left
unsettled; the harness does not replay). Their engineering outcome is therefore not demonstrated, so the free-provider limit
(#116) prevents any conclusion about A versus B coordination. Deliveries are only counted from the A harness log. No cost/token data was available. The raw per-run records and logs of this campaign were not retained in the repository, so the table is reported evidence, not independently reproducible output.
