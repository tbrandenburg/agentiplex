# Agentiplex collaboration view

Optional operator-side React Flow example for explaining and observing collaboration.
It does not replace the AMIS dashboard, change the daemon, or orchestrate agents.

## Start

Requires Node 22.12+ (or the starter's supported Node 20.19+) and Corepack.
From this directory:

```sh
corepack pnpm install --frozen-lockfile --ignore-scripts
corepack pnpm dev
```

Open http://127.0.0.1:5173/. The default **Illustrative replay** runs entirely
in the browser, with no daemon, credentials, inference or model account.
Click **Play story** for eight scripted scenes (about 44 seconds including
the final scene), or scrub the timeline and pause on a frame. Presentation
mode hides the source selector and playback controls; press Escape to exit.
Record at 1920×1080 with a screen recorder. The replay is a fictional
visual explanation, not captured telemetry or proof of runtime behavior.

## Public interactive showcase

The static showcase is intended for https://tbrandenburg.github.io/agentiplex/.
It contains only the illustrative replay; the live observer is disabled in
production builds. The public UI uses a scoped token-based stylesheet in `src/public.css`, a clickable eight-scene story list and balanced responsive metric grids. Phones default to a readable card overview of the same delivery projection, with a Network map toggle for the original interactive graph. No extra UI framework is required. Use the touch-friendly playback controls or Presentation
to start the branded film, and Exit film to return. No API requests, model
credentials or middleware processes are required.

The [Showcase workflow](../../.github/workflows/showcase.yaml) builds and tests
the production app under the repository subpath, captures a fresh marketing
MP4/GIF using the existing recorder, and publishes only the static build and
illustrative media on main. PR runs upload a preview ZIP and browser review
screenshots without deploying. To activate the public URL, a repository admin
must select GitHub Actions under Settings → Pages → Build and deployment →
Source. No live telemetry, demo logs or runtime state are published.

## Observe actual messages

In a separate terminal, from the repository root, start the existing isolated
provider-free team:

```sh
bash examples/engineering-team/demo.sh
```

Switch to **Live local demo** once the driver starts. The Vite development
server proxies only GET requests to the fixed trusted-local demo origin
http://127.0.0.1:18080. It does not forward credentials or accept an arbitrary
daemon URL. Do not expose it on a public network or point it at production
data. Use synthetic inputs; the admin event stream may contain identifiers.

The graph consumes the existing bounded `/api/v1/dashboard` snapshot,
polls every two seconds and refreshes on `/api/v1/events/stream` notifications.
Browser EventSource reconnects using the last event ID on retryable disconnects.
If the proxy returns an HTTP error that closes the stream, the observer opens a
new stream after one second; retained notifications may replay. Polling repairs
event gaps because snapshots, not stream notifications, determine graph state. A failed fetch marks the previous snapshot stale and stops edge
animation; it never silently switches to replay. Registered agents and their
last observed reachability are not inferred online status. Edges connect the
middleware to observed delivery recipients, not guessed sender-to-recipient
relationships. A pending pool stays a pool until assigned; broadcast children
are represented separately. Counters describe visible recipient records
from the bounded snapshot, not global totals or exact-once execution. The
dashboard does not expose a protocol for each live agent; no protocol is
inferred. The graph is fixed/read-only, with pan and zoom. This viewer
does not send, retry, acknowledge or cancel work.

Secure deployments are intentionally out of scope; use the existing
authenticated dashboard for them. The static production build and
`pnpm preview` expose only replay controls; live mode requires the dev proxy.

## Validation

```sh
corepack pnpm test
corepack pnpm build
```

Node tests cover pool assignment, broadcast child states, unresolved targets,
bounded event history, malformed snapshots and the scripted recovery ID.
Browser acceptance: open replay, play/pause/scrub to the restart and recovery
scenes, verify the unchanged quality delivery; switch to live, confirm the
real demo records, stop/restart the daemon and confirm stale/reconnected
status. No runtime or browser verification is implied by the unit tests.

## Template and design

Based on the official MIT-licensed
[React Flow Vite starter](https://github.com/xyflow/vite-react-flow-template/tree/e3a1d0cc0b41d8260fb60ae68ce873c96e342067):
the package manifest, upstream frozen pnpm lock and React/Vite entry pattern
are reused; the original starter notice is in `LICENSE.template`. The app
uses the free custom-node and built-in animated-edge patterns, not the paid
workflow-editor templates. Starter TypeScript/lint dev dependencies are
retained to preserve the unchanged upstream lock; this small example uses
JSX and dependency-free JS tests. The dark theme uses the same navy, teal,
blue and neutral tokens as [the architecture diagram](../../docs/assets/architecture.svg)
and [social banner](../../docs/assets/agentiplex-social-preview.jpg).
No new dependency enters the Go middleware or its release image.

## CI visual review

The existing Checks/examples job captures 1920×1080 Chromium screenshots in
`agentiplex-collaboration-review` (30-day retention). It exercises eight replay
scenes, presentation mode and the real six-agent engineering demo at the
queued, post-daemon-restart and recovered checkpoints. JSON snapshots and
layout measurements accompany screenshots. The real demo uses the same
original quality delivery ID through all three checkpoints. The checkpoint PNGs use fresh observers; a separate continuous live recording
uses one browser through daemon disconnect and recovery and asserts stale and
reconnected UI states. Both use the same existing demo driver.

To reproduce locally after dependency installation:

```sh
bash examples/collaboration-view/review.sh /tmp/agentiplex-review
```

Run from the repository root with ports 5173 and 18080–18086 free, the existing
engineering demo prerequisites and Chrome (`CHROME_BIN` overrides the executable).

### Video artifacts

CI also records the actual rendered Chromium viewport, including animated edges,
using monotonic timestamps at a target capture cadence of 24 fps (actual cadence
is recorded). FFmpeg encodes 1920×1080 30 fps H.264 MP4 masters; this resamples the
capture rather than claiming 30 unique source frames per second. The marketing
replay is also encoded as a looping 960×540 12 fps GIF. Both are silent. Video
contact sheets, keyframes extracted from the encoded video and timestamped JSON
recording reports are included. The marketing replay is illustrative; the live
video shows the actual six simulator endpoints and a continuous browser through
the existing driver’s stop/restart/recovery, including stale data and reconnect.
CI uses Chrome and installs FFmpeg/ffprobe if missing; these are example-only tools.

Presentation mode is a dedicated branded explainer: enter Presentation and press Space to play/pause, Escape to return. The eight story scenes are bookended by opening and closing titles. Active deliveries use moving particles; queued work stays still. The recording targets 24 capture frames per second, with achieved cadence reported separately from the encoded 30 fps MP4. Live view still uses the original bounded snapshots and events. The marketing film remains explicitly illustrative.
