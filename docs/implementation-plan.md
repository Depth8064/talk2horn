# talk2horn: Investigation And Implementation Plan

**Status: implementation proposal with the owner's FFmpeg decision recorded;
not blanket contract approval or an implemented feature.**

Researched 2026-12-02. This document distinguishes upstream documentation,
community observations, engineering recommendations, and executed local checks.
No console, SIP credentials, horn, or live audio was accessed.
The [second-pass encoder investigation](#second-pass-encoder-investigation)
adds executed codec tests and supersedes the initial source-only uncertainty
about whether the pure-Go FDK candidate can encode the required format.

## Executive Recommendation

### Superseding owner decision: browser-first setup

The owner subsequently rejected the CLI-first milestone and selected a usable
web UI from the start, built up in parts. The first application slice is
administrator login, environment/.env bootstrap with forced first password
replacement, saved server-side Protect settings, and read-only device discovery.
Built-in login is required even behind a reverse proxy. See the
[WEB contract](contracts/web.md) for owner choices versus implementation defaults.

The older no-new-web-UI proposal and required `--discover` milestone below are
retained as historical proposals and are superseded, not additional deliverables.
Discovery now runs from the authenticated browser. Hardware audio testing still
precedes SIP; its eventual UI replaces a required `--test-zone` CLI workflow.
This slice deliberately does not install FFmpeg before audio exists.

On 2026-12-04 the owner reported that console sign-in/discovery now works and
provided an inventory screenshot; this is operator-reported evidence, not an
independently executed account/hardware test. The next UX slice separates
Protect sign-in and its authenticator dialog from inventory discovery. Its
incremental filter hides explicit false speaker flags, keeps unknowns visible,
and offers full-inventory diagnostics. A paging model allowlist remains a later
decision. Camera paging is excluded for now; future support depends on resolving
cross-device synchronization rather than merely detecting a speaker flag.

### Owner requirement: multiple Protect consoles

On 2026-12-04 the owner clarified that the bridge must eventually integrate
multiple independent Protect consoles in one instance; initial testing can use
one console. The implemented setup currently stores one connection. Do not treat
that first-slice limitation as the final configuration model.

Owner sequencing decision on 2026-12-04: defer multi-console implementation
until a working end-to-end prototype exists. The next prototype work is
single-console physical horn playback, followed by zones and SIP. Multi-console
support remains a requirement, not a prerequisite for that prototype.

Proposed follow-up after the end-to-end prototype:

- Give each configured console a stable application-owned ID and display name,
  with independent credentials, TLS settings, session state, and discovery status.
- Identify a horn by `(console ID, device ID)` throughout zone membership,
  locking, and playback; do not assume device IDs are globally unique.
- Preserve the current saved connection and credentials during an explicit,
  tested migration to multi-console settings.
- Keep each console's inventory/errors separate so a failed console cannot be
  mistaken for an empty inventory or block setup of another console.
- Refine cross-console zone membership, partial-failure/answer policy, and
  timing requirements with the owner before implementing paging across consoles.

These are design recommendations, not implemented support or approval of a
specific migration format or cross-console failure policy.

### Owner-selected prototype audio test (2026-12-04)

After improving inventory filtering, the owner requested a gentle test tone
before Talk integration and selected runtime FFmpeg generation rather than an
embedded encoded asset. The implementation uses an explicitly confirmed,
bounded single-horn test on an adopted AI Horn Speaker. It does not write
Protect volume or alarm settings. Conservative digital level and fades do not
prove safe physical loudness; the operator must check volume and surroundings.
See WEB-007 for the prototype defaults, transport boundaries and acceptance
cases. Physical playback remains an operator verification gate before SIP.

### API-key pairing and local detection feasibility (2026-12-04)

Subsequent owner clarification selected UniFi password plus authenticator-code
login. The UI now supports the console's HTTP 499 challenge using a code supplied
by the operator, with bounded submissions and memory-only console sessions.
This supersedes the earlier local-only/no-interactive-MFA onboarding limitation.
It is not a hosted OAuth flow or federated SSO implementation. Real account
acceptance on Fabric-managed firmware and live horn authorization remain unverified.

The owner prefers account-based onboarding over requiring local-only accounts
and selected API-key feasibility investigation before adding a private account/MFA
flow. The current implementation still uses console session authentication.

Executed source inspection of Ubiquiti's
[Protect v7.4.114 OpenAPI document](https://developer.ui.com/protect/v7.4.114/openapi.json)
and [endpoint index](https://developer.ui.com/protect/v7.4.114/llms.txt) established:

- The documented authorization header is `X-API-Key`; keys are generated through
  Site Manager according to the
  [official onboarding documentation](https://developer.ui.com/protect/v7.4.114/gettingstarted).
  There is no documented third-party OAuth consent flow in these inspected sources.
- Local Integration API speaker inventory is
  `GET /proxy/protect/integration/v1/speakers`.
- The specification has a camera talkback-session endpoint but no corresponding
  live speaker/horn streaming endpoint. Its speaker `test-sound` operation starts
  a device sound test; it is not an arbitrary live audio input.
- Official WebSocket documentation says
  [Cloud Connector does not support WebSockets](https://developer.ui.com/protect/v7.4.114/get-v1subscribedevices).
  Cloud inventory access must not be presented as a verified cloud audio path.

Conclusion: key-based inventory is documented, but API-key-only live horn paging
remains an explicit feasibility gate. Do not replace session authentication or
advertise a functioning UniFi sign-in button based only on inventory support.
Real console versions, key acceptance, horn authorization and physical audio
still need operator/hardware verification; no such check was executed here.

UniFi UDP discovery has
[community evidence on UNVR](https://github.com/gregcube/unifi-mimic).
The local-detection slice uses an on-demand bounded UDP query and displays
candidate addresses without logging in or persisting a connection automatically.
Broadcast/multicast reachability, model filtering and Docker/VLAN isolation can
limit results; manual addresses remain supported. Local simulation is not proof
that a particular UNVR firmware answers discovery.

The bridge is plausible, but the original handoff is not yet a build-ready
specification. Use one Go daemon plus separately packaged FFmpeg in a Docker-first
deployment. This explicitly supersedes the handoff's no-external-runtime-tools
restriction. Before building the full SIP bridge:

1. Establish the exact console, Talk, Protect, and horn firmware versions and
   confirm third-party extension provisioning.
2. Discover actual speaker resources and query their talkback configuration.
3. Package and validate a reviewed FFmpeg build for the required wire format.
4. Demonstrate intelligible, sustained playback on a physical horn.
5. Only then integrate incoming SIP calls and overlapping zones.

Do not silently substitute another sample rate or change the selected runtime
dependency policy. No backend is implemented yet. Successful WebSocket writes
still do not prove successful paging.

### Owner decision: FFmpeg audio backend

On 2026-12-02 the owner selected FFmpeg: "im fully on board with ffmpeg as the way
to go". The owner previously identified Docker as their expected deployment.

- Use FFmpeg's native AAC encoder, not `libfdk_aac`, for the initial backend.
- Package a pinned, reviewed FFmpeg build and its required runtime libraries in
  the image at build time. Do not download executable tools during daemon startup
  or incoming calls, or embed/extract an executable from the Go binary for v1.
- Keep the Go daemon CGO-free where practical; this does not mean FFmpeg or the
  resulting image is free of native runtime dependencies.
- Keep the application's own code MIT-licensed while carrying the separate
  FFmpeg/build dependencies' applicable notices, licenses, and source materials.
  Final build configuration and distribution compliance still require review.
- Do not build a custom AAC encoder or maintain a second pure-Go backend in v1.
  The earlier comparison below is retained as investigation evidence, not an
  outstanding backend-selection task.

This decision selects the backend. It does not approve every proposed timeout,
failure policy, platform, or latency target, nor establish hardware compatibility.

## Findings That Change The Handoff

### 1. AI Horn discovery must include speakers

The handoff places horns in `cameras` or `chimes`. Ubiquiti documents a
`GET /v1/speakers` Integration API resource [S1]. A community implementation
tested on Protect 7.1.x locates the AI Horn in `bootstrap.speakers` and uses
internal `/api/speakers` routes [S3].

Recommendation: make speakers the primary horn discovery path. For a
session-authenticated client, inspect `/proxy/protect/api/bootstrap` and the
speaker resources supported by that version. Include cameras/chimes only as
explicit compatibility paths, not as evidence that any device with a speaker
supports the horn protocol.

Report the resource/model key, connection state, and talkback capability as well
as ID, name, model/type, MAC, and host where available. Missing fields are unknown,
not fabricated empty success values. Deduplicate IDs and make `--discover`
read-only: it must not open a talkback session or play sound. Unsupported
collections, denied access, and malformed responses need distinct diagnostics.

### 2. There are public and private talkback APIs, not one universal protocol

The private `wss://<console>/proxy/protect/ws/talkback?speaker=<id>` flow has
community evidence for AAC-LC ADTS, mono, 24 kHz, with one full frame per binary
message and a console-to-device UDP relay [S3, S4]. The same reference queries:

```text
GET /proxy/protect/api/talkback/speaker/<id>
```

Its expected response includes codec, sample rate, channels, and UDP port.
This is a firmware-dependent internal API, not a Ubiquiti compatibility promise.

Separately, Ubiquiti documents a public
`POST /v1/cameras/{id}/talkback-session` endpoint returning `url`, `codec`,
`samplingRate`, and `bitsPerSample` [S2]. Its documented example is an
`rtp://...:7004` URL with `opus`, not AAC-over-WebSocket. Camera support does
not establish AI Horn support. Different API layers may also describe different
legs of a transcoding path; an Opus device setting does not by itself disprove an
AAC WebSocket input.

Recommendation: inspect the target firmware's public speaker/talkback facilities
first. Prefer a documented route if it supports the actual horn and live paging.
Otherwise explicitly scope v1 to the verified private WebSocket flow. Reject
incompatible media settings instead of assuming every device accepts 24 kHz AAC.
Do not implement both transports speculatively.

#### WebRTC investigation: public doorbell reference

The owner subsequently approved bounded diagnostic comparisons rather than
production transport selection. A public MIT-licensed
[doorbell implementation](https://github.com/pnoffke/unifi-protect-door-entry/tree/fa1ee03f31ab28c1ad4371103d60c994c499328f)
provides a concrete native WebRTC lead, not evidence that the AI Horn works
with it. Its [signaling client](https://github.com/pnoffke/unifi-protect-door-entry/blob/fa1ee03f31ab28c1ad4371103d60c994c499328f/custom_components/unifi_protect_door_entry/webrtc_client.py)
opens an authenticated `/api/ws/webrtc/local` WebSocket to exchange an initial
offer/answer; its [browser card](https://github.com/pnoffke/unifi-protect-door-entry/blob/fa1ee03f31ab28c1ad4371103d60c994c499328f/src/unifi-protect-door-entry-card.js)
then opens `api:1` and `ws:/api/ws/webrtc/signaling` data channels and requests
livestream/talkback through their framed messages. It attaches microphone audio
to a negotiated WebRTC sender. This is distinct from the direct UDP/RTP
experiment and has not been implemented or verified in talk2horn.

The owner's native capture showed active Opus/WebRTC and audible playback even
though a talkback request reported `filterAddr required`; the error's role is
unknown. Do not invent a value or treat that response as the proven cause of
AAC failure. External STUN used by the reference is not authorization for this
local-first daemon to contact third-party services. Future implementation must
separately define network, signaling, cancellation, privacy and hardware
verification boundaries before claiming compatibility.

### 3. Audible reliability is a release blocker

The community reference reports occasional garbling on Protect 7.1.x even from an
idle sender and suspects a firmware/transcoding issue [S3]. That is an observation,
not a confirmed diagnosis or proof that all firmware is affected.

It also uses an approximately 0.4-second startup lead, a 0.4-second arming wait,
900 ms of leading silence, and a final drain wait [S4]. These are empirical
settings for that setup, not independently verified universal requirements.
Its initial lead causes a bounded startup burst; do not copy it while claiming
the sender never bursts.

Recommendation: measure behavior on the intended versions with speech as well as
tones. Test first-word preservation, sustained speech, and final-word playback.
If the private path is not reliable, stop and evaluate an available documented
media path or a supported SIP paging endpoint. Native TTS is useful for generated
announcements but is not a replacement for live caller audio.

### 4. The recommended AAC dependency is ambiguous

The handoff's library links are incomplete. These are different projects:

| Candidate | Verified upstream evidence | Recommendation |
| --- | --- | --- |
| `github.com/gen2brain/aac-go` | VisualOn-based encoder with a CGO implementation, not the claimed pure-Go FDK port [S5] | Does not satisfy the proposed CGO-free path |
| `github.com/tphakala/go-aac` | Pure-Go FFmpeg-derived AAC; README restricts encoding to 44.1/48 kHz; LGPL-2.1-or-later [S6] | Not a drop-in 24 kHz encoder |
| `github.com/daniel-sullivan/go-mediatoolkit/libraries/aac` | Pure-Go FDK-derived path selected by `CGO_ENABLED=0` and `-tags aacfdk`; packet-oriented raw AAC output [S7] | Strongest candidate found, but requires an exact-format feasibility test and license review |

For the FDK candidate, the public API consumes normalized `float64` PCM and returns
raw access units. ADTS is a separate container concern; the handoff's proposed
`TransMux` configuration is not this API. Source inspection confirms a native
1024-sample AAC-LC encoder path, but the inspected native encode/decode gate uses
44.1 kHz, not our 24 kHz/mono/64 kbps configuration [S7]. No candidate was built,
benchmarked, or independently decoded during the initial source-only pass.
The second-pass tests below now establish a working exact-format path locally.

The module declares Go 1.26. The starter currently declares Go 1.27.4. Both are
compatible with the handoff's broad "1.23+" wording, but neither establishes that
the application can build with Go 1.23. Choose and test the actual supported floor.
Import only the necessary packages; the toolkit's module includes unrelated
facilities, which does not mean they are all linked into this executable.

### 5. Read license text, not just package summaries

The FDK candidate's README/licensing summary understates the actual license
conditions. The vendored `COPYING` explicitly requires carrying the license and
making the codec's complete source and modifications available free of charge to
binary recipients, along with modification notices where applicable [S8].
It also explicitly grants no patent license.

A Go port retains the source engine's obligations. Do not treat it as MIT-only,
infer that all AAC patent concerns have expired worldwide, or claim that a
single-binary delivery eliminates license obligations. Before distributing,
review the applicable source, notices, provenance, source-offer/delivery mechanism,
and patent considerations with qualified advice where needed. A source
distribution accompanying the binary may still preserve the no-runtime-tools
goal; approving that distribution approach is a separate decision.

### 6. SIP third-party provisioning exists, but verify the actual installation

Ubiquiti's Access interoperability guide explicitly describes
`Talk > Phones > Add Third-Party Device`, then copying SIP server host, username,
and password from Overview [S9]. This supports the basic integration direction.
It does not prove availability on every console, Talk version, account, or
licensing arrangement. Do not confuse third-party device provisioning with adding
a SIP trunk/provider or Talk Relay.

Treat extension/dialed number, authentication username, and SIP realm/domain as
separate concepts. The examples `800` and `801` are placeholders; the provisioned
username need not equal the dialed extension.

`github.com/emiago/diago` and its `github.com/emiago/sipgo` foundation are real
candidates. Diago's current README describes a media API migration and separates
dialog sessions from returned media objects [S10]. Pin a reviewed revision/release
and test its actual APIs rather than building against stale example signatures.

### 7. TLS verification should not be unconditionally disabled

A self-signed certificate is not a reason to require insecure TLS in every
deployment. Recommendation: use normal certificate validation by default; support
a configured private CA/trusted certificate, and make `insecure_tls: true` an
explicit, prominently warned local-lab exception. This is a proposed change to
the handoff, not an already approved default.

Apply the same dedicated HTTP transport to API calls and WebSocket upgrades.
Do not mutate the global default transport. Keep credentials and cookies on the
configured console origin; reject redirects or unexpected stream destinations
that would forward credentials elsewhere.

Use the least-privileged dedicated local account that actually works. Do not
assume full console administration is required without testing permission scope.
Internal cookie/CSRF authentication and Integration API key authentication are
different mechanisms, not interchangeable [S3].

Capture both `X-CSRF-Token` and `X-Updated-Csrf-Token` where returned. Use a cookie
jar so replacements and expiration are honored. Coordinate concurrent login
refreshes, retry an eligible failed request/upgrade at most once, and surface
persistent 403 responses as possible permission failures. An established
WebSocket generally closes rather than returning a new HTTP 401; define that
failure separately. Do not replay old speech automatically after reconnection.

### 8. Configuration library maintenance has moved

Do not choose `gopkg.in/yaml.v3` simply because it appears in the handoff.
The YAML organization-maintained repository says v3 is frozen/security-only and
recommends its v4 import path for new projects [S12].

Recommendation: evaluate `go-yaml.in/yaml/v4` at dependency selection time and pin
a reviewed version. Strict typed decoding, unknown-key rejection, and explicit
environment override rules matter more than hiding parsing behind a large
configuration framework. This is a recommendation, not a dependency installed now.

## Proposed Runtime Design

Keep the implementation small: one command, focused internal packages, no new
web UI, database, general event bus, or codec-plugin architecture for v1.

```text
cmd/talk2horn       CLI, signals, process wiring
internal/config    strict YAML, env overrides, validation
internal/protect   auth, discovery, supported talkback transport
internal/audio     PCMU decode, FFmpeg process/pipes, ADTS framing
internal/paging    reservations, session lifecycle, paced fan-out
internal/sip       registration, dialogs, SDP, RTP ingress
```

These are proposed boundaries, not instructions to create empty packages.
Keep small helpers together until an actual boundary is needed.

### Selected audio process boundary

```text
Go: RTP validation/jitter handling -> decoded PCM
  -> FFmpeg stdin: resampling/gain -> native AAC-LC -> ADTS stdout
  -> Go: complete-frame parsing -> pacing -> horn WebSockets
```

Use one persistent FFmpeg child per active call, not per packet or horn.
Invoke it directly with an argument list, never through a shell. Bound all pipe
buffers, consume stdout and stderr concurrently, surface nonzero exits, and cancel
or terminate/reap the child within the session's shutdown deadline. Do not record
audio to temporary files in normal operation. Detect a missing or incompatible
FFmpeg executable before accepting paging calls.

The exact PCM handoff and pre-roll composition remain implementation details to
validate. Keep one coherent sample timeline through warmup, chime, and speech.
Go owns ADTS frame boundaries and monotonic pacing; do not rely on stdout read
sizes or FFmpeg's `-re` option to pace the horn.

### Call lifecycle and ownership

```text
INVITE -> validate caller/zone/SDP -> atomically reserve horns
       -> prepare all horn sessions -> answer -> warmup/chime
       -> relay speech -> stop/drain as appropriate -> close -> release
```

- Use one reservation manager with a short mutex-protected horn-owner map.
  Checking and reserving the entire deduplicated horn set must be atomic. Never
  wait for a busy horn while holding another horn, or reject disjoint zones.
  Return `486 Busy Here` for a true local ownership conflict.
- Reserve before network setup and release only after bounded teardown. Cover
  setup errors, CANCEL, missing ACK, BYE, RTP timeout, maximum duration, and process
  shutdown. Retransmitted SIP requests must not create another paging session.
- Prefer all-or-nothing startup for a zone: if a required horn cannot start, close
  prepared sessions and fail before `200 OK`. Mid-call degradation policy needs
  an owner decision. Device/network failure is not automatically a SIP 486.
- Treat 120 seconds as a proposed hard maximum, independent of a shorter
  no-media timeout and setup deadline. Never reset the hard deadline on packets.
- In-memory reservations only coordinate one process. Run one active bridge per
  horn inventory initially. Other Protect clients can still compete for talkback;
  investigate device busy behavior and document that local locking cannot stop it.

### Audio correctness and latency

- Negotiate PCMU first. Do not advertise PCMA, Opus, or any other codec until its
  decode path exists. Decline incompatible offers with `488 Not Acceptable Here`.
  SDP should express receive-only media for the paging direction unless the
  chosen caller-readiness cue requires an intentional send path.
- Parse RTP headers properly, including extensions, padding, CSRCs, sequence
  wraparound, and timestamps. Do not assume every UDP datagram is 160 audio bytes
  or reject otherwise valid non-20-ms packetization. Bound reorder/jitter storage,
  discard duplicates and late packets, and conceal missing audio on a media clock.
  Ignore only negotiated non-speech events such as telephone-event.
- Add explicit RTP bind range and advertised address settings. A SIP bind address
  of `0.0.0.0` is not a usable SDP media destination. Prefer a routed local network,
  not NAT traversal or Internet-facing SIP in v1.
- Let FFmpeg handle stateful resampling from 8 to 24 kHz. Validate its configured
  filtering, gain, and delay rather than implementing a separate Go FIR pipeline.
- One 20-ms PCMU packet yields 480 samples at 24 kHz, not one 1024-sample AAC
  frame. Preserve residual samples across packets and stages. Thirty-two such
  packets yield exactly fifteen AAC frames.
- Apply gain through the selected FFmpeg pipeline with headroom and safe sample
  conversion; propose 0 dB by default,
  not an unconditional +3 dB that can clip an already full-scale caller.
- Separate amplifier warmup silence from an audible chime. A chime sent during
  amplifier wakeup may itself be clipped. Start receiving RTP immediately when
  appropriate; buffer a bounded amount during warmup or provide a caller readiness
  cue. Do not silently drop the caller's first second or let buffering grow forever.
  Preserving immediate speech adds approximately the warmup interval to latency;
  it does not disappear after the pre-roll.
- Keep one encoder per active call, not per horn. Confirm profile, sample-rate
  index, channel config, frame length, encoder priming, and final flush behavior.
  A 900-ms warmup is 21,600 samples, not an integral number of AAC frames.

### Pacing and fan-out

- Schedule from a monotonic origin and absolute sample counts:
  `t0 + frameIndex * 1024 * time.Second / 24000`. Do not truncate the interval to
  42 ms or assume a ticker delivers every missed tick.
- Give each horn one long-lived writer and a small bounded queue of immutable
  frames. Do not launch an unbounded goroutine per horn per frame.
- A 100-ms write deadline is longer than two AAC frame intervals. It is an upper
  failure bound, not permission to block the common producer. A slow horn must
  exhaust only its own bounded queue and trigger an explicit policy.
- Plan for terminal mid-frame/write failures; do not assume a timed-out WebSocket
  remains usable. Keep the read/control path active for close/ping handling
  (the proposed `coder/websocket` offers `CloseRead` for write-only clients [S11]).
- Do not catch up an arbitrarily late sender with a burst. Define an allowed
  lateness budget and terminate/report an unhealthy stream rather than replaying
  stale announcements. Tune any startup lead only after hardware measurements.
- Drain finite test audio before graceful closure. For hangup/shutdown, prioritize
  bounded stop latency and define how much queued audio may still sound.
- Concurrent WebSocket writes do not guarantee sample-synchronous horns. Measure
  start skew and drift; no sample-accurate multi-speaker promise in v1.

### Configuration and operations

Retain the handoff's single YAML plus environment approach, subject to strict
validation and these proposed additions:

| Area | Proposed fields/rules |
| --- | --- |
| Protect | CA/certificate trust option, explicit insecure exception, API/setup/write timeouts |
| SIP | realm/domain if needed, local/advertised address, bounded RTP port range, registrar source allowlist |
| Audio | separate warmup/chime settings, validated gain bounds, fixed verified wire format initially |
| Paging | hard duration, no-media timeout, bounded jitter/warmup/writer buffers, startup/failure policy |
| Zones | unique extensions, nonempty horn lists, duplicate horn IDs rejected within a zone; overlap across zones permitted |
| Secrets | typed explicit env names, including a documented per-zone mechanism; no generic accidental string interpolation |

Do not commit real `config.yaml`, credentials, cookie jars, captured media, or
unredacted bootstrap/SIP dumps. Supply placeholders in `config.example.yaml` when
configuration is implemented and ignore the real config. Validate before login
or registration. `--discover` should require Protect settings only; a test command
should not require unused SIP passwords.

Expose structured, redacted logs for call/session/zone outcomes, registration
state, packet loss, queue depth, encoder time, send lateness, and horn disconnects.
Never log passwords, authorization/cookie headers, or audio payloads by default.
Do not record audio in normal operation. Avoid adding an HTTP listener just for
template compatibility; decide daemon health reporting when deployment requires it.

SIP registration is not caller authorization. Restrict signaling to the expected
Talk server/network, validate media sources against negotiated peers, and treat
caller identity headers as untrusted without PBX-side policy. Define which callers
may page which zones before deployment.

Run non-root with bounded resources and graceful signal handling. Host networking
on Linux can simplify SIP/RTP containers but is not portable Docker networking
on macOS; document published UDP ranges and advertised addresses if using bridge
networking. Include required CA material in minimal images. `CGO_ENABLED=0`
avoids CGO linkage in the daemon, not FFmpeg's native dependencies. macOS still
depends on operating-system facilities and should not be described as a fully
static Linux-style executable.
Systemd packaging is Linux-only.

## Revised Milestones And Acceptance Gates

| Stage | Deliverable | Gate before proceeding |
| --- | --- | --- |
| 0: compatibility and feasibility | Firmware inventory, reviewed dependencies/licenses, exact codec spike, drafted paging contract | Actual supported protocol selected; 24 kHz mono AAC-LC at 64 kbps proven if using private WS; Talk provisioning confirmed |
| 1: configuration and discovery | Strict config/env parsing, redacted errors, auth/cookie/CSRF handling, `--discover` with structured output | Fixture tests cover real resource shapes/auth failures; operator confirms real IDs and capabilities without playback |
| 2: standalone playback | `--test-zone <ext>`, bounded writers, framing/pacing, warmup and clean stop | Physical horn plays intelligible speech and test tone, first/last words intact, across repeated long runs and all intended horns |
| 3: SIP integration | One extension first, then multiple registrations, PCMU SDP/RTP path, reservations, timeouts | Talk calls work; overlapping zones get 486 with no partial page; disjoint zones coexist; cancellation/failure releases resources |
| 4: packaging and operations | Reviewed toolchain/deps, Linux image, systemd unit, operator runbook, readiness semantics | Native Linux/macOS evidence on supported architectures, image/network checks, recovery tests, release/license artifacts reviewed |

Do not postpone licensing or exact-format encoding until stage 2, or treat a
three-second tone as sufficient evidence for sustained live speech.

### Focused verification to add with implementation

- Auth: cookie rotation, both CSRF header names, coordinated refresh, bounded
  retry, permanent permission failure, TLS validation, credential-safe redirects.
- Discovery/config: speakers plus version-specific fixtures, unavailable optional
  endpoints versus 401/403, missing metadata, unknown keys, duplicate extensions,
  invalid durations/ranges, env precedence, no leaked secrets.
- Audio: known PCMU vectors, packet-boundary-independent resampling/chunking,
  packet loss/reorder/wraparound, clipping, valid ADTS parsing, priming and final
  samples. Verify FFmpeg pipe backpressure, stderr draining, startup/exit errors,
  cancellation, child cleanup, and output against independent fixtures/decoders.
- Timing: deterministic fake-clock tests assert exact frame count/sample-derived
  deadlines and no cumulative rounding drift. Inject slow/failed horn writers
  and bounded-queue exhaustion; real-time tests report measured jitter separately.
- Session: simultaneous overlapping requests, disjoint zones, rollback on partial
  startup, INVITE retransmission, CANCEL/ACK/BYE races, no media, hard timeout,
  console restart, graceful termination, and immediate subsequent call.

Proposed acceptance targets for owner review: 120-second maximum calls, no clipped
first/last words, no unbounded memory/goroutine growth, and no stale-audio catch-up.
Still to set after a hardware baseline: maximum steady-state speech latency,
acceptable horn-to-horn skew, loss tolerance, and p95/p99 send/encode budgets.
Nominal AAC frame time is exactly `1024/24000` seconds; do not invent hardware
quality thresholds and then claim them verified.

## Scope And Decisions Still Open

Owner-requested direction: initialize from `mstrhakr/go-template`, plan a
Talk-to-Horn bridge, and investigate rather than blindly trust the handoff.
The FFmpeg selection above records a subsequent explicit owner decision;
other proposed behavior remains subject to refinement.

Decisions to settle before the relevant implementation:

1. Target console/Talk/Protect/horn versions and supported OS/architecture matrix.
2. Private WebSocket transport versus a proven documented alternative.
3. Exact FFmpeg version/build, runtime packaging, and license/source-distribution
   materials; backend selection itself is settled.
4. Caller experience during warmup: buffered immediate speech versus an explicit
   readiness cue; acceptable added latency.
5. All-or-nothing versus partial zone service, especially a mid-call horn failure.
6. Caller/zone access policy, maximum duration, and security defaults.
7. Repository owner/name/module path, daemon naming (`talk2horn` is the proposed
   binary), and removal of the inherited demo web surface.

Keep the inherited template intact for this planning step. In the first approved
implementation change, adapt module/import paths, command/build/release identity,
container health assumptions, docs, and tests together. Do not retain an unused
demo UI and browser stack as a permanent daemon dependency, but do not delete the
template's validation/security controls indiscriminately either.

Draft the actual paging contract under `docs/contracts/` before behavioral work.
Repository contract decisions and verification inherited from the template are
not automatically owner approval or executed evidence for this project. Create
a GitHub repository, change settings, push, or publish only with authorization.

## Executed Local Verification

Windows amd64, 2026-12-02:

- Initialized a local Git repository on `main`; copied upstream snapshot
  `f281859b8c912ab7e251c7b2a6ddcaf6e663393b` without its commit history.
  The only remote is named `template`; no `origin`, GitHub repository, authored
  commit, push, settings change, or publication was created.
- Retained upstream MIT license and all starter source/delivery files.
- `go test ./...`: passed all three inherited Go packages with automatic toolchain
  resolution enabled. This tests the starter, not SIP, codecs, or horns.
- `go version` inside the module resolved Go 1.27.4 on Windows amd64.
- `go vet ./...`: passed on the inherited Go code.
- `node scripts\contracts.mjs`: passed the two inherited contracts' structural
  checks; does not establish their approval or application correctness.
- `node --test tests\unit\github-actions.test.js`: passed one inherited tooling test.
- `GOTOOLCHAIN=local go test ./...`: could not run because installed Go 1.27.3 is
  below the starter's declared 1.27.4. The subsequent ordinary Go test succeeded.
- `make check`: attempted, blocked because GNU Make is not installed.
  `make docs` was not run; GNU Make and Hugo were not found on PATH during tool
  discovery. The source-only plan is not part of the published Hugo content tree.

At initial bootstrap, not executed: complete JS/browser/race suite, workflow/security/container checks,
Hugo build, native Linux/macOS checks, any proposed codec build or benchmark,
Talk registration, Protect login, physical playback, or latency/skew measurements.
No application dependency was added or runtime behavior changed for this plan.
The second-pass section below records subsequently executed codec checks.

## Second-Pass Encoder Investigation

Executed 2026-12-02 after the owner requested another library search and
authorized downloading FFmpeg/tools for independent validation. Tests ran in an
isolated module in session storage; the application's module/dependencies and
runtime remain unchanged.

### Updated shortlist

| Candidate | Second-pass finding |
| --- | --- |
| `daniel-sullivan/go-mediatoolkit/libraries/aac` | Built and encoded successfully with CGO disabled at the exact required format; independently decoded with both the FFmpeg-derived Go decoder and FFmpeg itself |
| `tphakala/go-aac` | An executed constructor test rejects 24 kHz explicitly; still not a drop-in encoder for this target |
| `qrtc/fdk-aac-go` | Real CGO bindings exposing AAC-LC, sample rate, bitrate, and ADTS settings; requires installed FDK headers/library; API readback showed last push in 2023; not built here |
| `gen2brain/aac-go` | VisualOn CGO wrapper; source has one package-global native handle and its streaming wrapper treats a short read as end-of-input; not suitable as-is for concurrent live calls |
| `asticode/go-astiav` | Active FFmpeg C bindings; inspected README requires FFmpeg n9.0; can avoid a child process but adds native build/API compatibility work; not built here |

These are encoder findings, not GitHub popularity rankings. Many other Go AAC
packages found in searches implement decoding, ADTS parsing, or media transport,
not PCM-to-AAC encoding. No better verified pure-Go drop-in was found.

### Independent tools and integrity

Downloaded the Windows x64 LGPL shared FFmpeg build from the GitHub project linked
by FFmpeg's official download page. Verified the complete archive against the
SHA-256 published in its GitHub release metadata before extracting or executing:

```text
Archive: ffmpeg-n9.1-latest-win64-lgpl-shared-9.1.zip
SHA256: d8a723a5e012b96657162a559598dab3e758544fb8c829fb2e3c42887e86f6f9
Reported version: n9.1-7-gb19b76de55-20261202
libavcodec: 63.24.100
```

The download URL uses a mutable `latest` tag; the recorded content hash pins
what actually ran. Matching publisher metadata establishes download integrity,
not an independent reproducible-build or signing attestation.
Tools stayed in session storage; no global installation or PATH change.
This build has `libfdk-aac` disabled, so its native AAC encoder/decoder is
independent of the tested FDK-derived Go implementation.

### Executed tests

Pinned encoder module:
`github.com/daniel-sullivan/go-mediatoolkit@v0.0.0-20260728023606-25d6556fb656`.
Pinned separate Go decoder:
`github.com/tphakala/go-aac@v0.0.0-20261107100859-7e55138accd6`.

The isolated test command used `CGO_ENABLED=0` and:

```text
go test -tags aacfdk -v -count=1 -timeout=180s ./...
```

The FFmpeg validation tests additionally received explicit FFmpeg/ffprobe
executable paths through their test-only environment variables.

- Generated an original spoken phrase locally using Windows speech synthesis.
  Converted it through 8 kHz PCMU and then to 24 kHz mono PCM to model telephone
  audio rather than testing only high-quality source speech.
- Tested silence, a changing telephone-band tone mixture, abrupt high-level tone
  bursts, approximately 12.5 seconds of speech, and 120.021 seconds of repeated
  speech content. This was batch encoding of two minutes of content, not a
  two-minute wall-clock pacing or network soak test.
- Configured AAC-LC, 24 kHz, mono, nominal 64 kbps, 1024 PCM samples per frame.
  Used the candidate's ADTS writer and separately checked the ADTS headers.
- `ffprobe` confirmed AAC profile LC, sample rate 24000, one channel, and exactly
  1024 decoded samples in every inspected frame.
- FFmpeg decoded every fixture using `-xerror -err_detect explode`, without
  reported errors. Decoded sample counts matched the encoded frame counts.
- Four zero PCM frames were appended as a conservative test drain, then the
  entire input waveform, including its beginning and end, was compared after
  measured delay compensation. This proves sufficient padding for these cases;
  it does not establish a general minimal flush contract.
- Independently encoded the same inputs with FFmpeg's native AAC encoder at the
  same nominal target bitrate and decoded them for comparison.

Final run, Windows amd64:

| Input | Pure-Go FDK correlation | Pure-Go FDK waveform SNR | FFmpeg-native waveform SNR |
| --- | --- | --- | --- |
| Telephone-band tone mixture | 0.999969 | 39.69 dB | 43.93 dB |
| Abrupt tone bursts | 0.999599 | 30.93 dB | 42.47 dB |
| PCMU-round-tripped speech | 0.999444 | 29.15 dB | 39.56 dB |
| 120-second repeated speech | 0.999439 | 29.19 dB | 39.73 dB |
| Silence | Exact digital silence after decode | Not applicable | Exact digital silence after decode |

Correlation was used to align streams; SNR compares the full available source
waveform after alignment, without fitting away gain errors. These measurements
are a small synthetic corpus, not perceptual speech-quality scores, listening
results, or a general ranking of AAC engines.

The measured pure-Go path's alignment delay was 2048 samples (85.33 ms).
FFmpeg native's was 1024 samples (42.67 ms). Neither number includes the application's
jitter buffer, resampler, horn warmup, sender queues, network, or speaker decoder.
The Go stream averaged approximately 65.3 kbps including ADTS headers.

In the final batch run the Go encoder spent 470.8 ms in encode calls for the
120-second content plus padding. The maximum measured encode call was 9.86 ms;
an earlier run observed a 42.63-ms outlier. Host scheduling and timer resolution
affect these numbers. They establish useful throughput headroom on this Windows
machine, not a guaranteed per-frame deadline or Linux/ARM performance.

### Recommendation after testing

There is now a **locally demonstrated pure-Go encoder option**, not just a
README claim. If avoiding native tools matters, a thin adapter around the
go-mediatoolkit AAC package is worth a physical-horn trial; writing an encoder
from scratch is unnecessary at this stage.

The owner subsequently selected bundled FFmpeg for Docker-first deployment:
the tested native encoder had lower waveform error and half the measured alignment
delay on this corpus, and FFmpeg also supplies the resampler. This is now the
selected v1 backend, not a proposal to implement both. Its exact build still
requires license/distribution review.

Neither path is "perfect": AAC is lossy, and a valid independently decoded stream
does not prove horn compatibility, intelligibility on physical hardware, synchronized
zones, bounded live-stream latency, multi-call safety, or clean behavior under
packet loss. Those remain explicit acceptance gates.

## Sources

Source inspection establishes what upstream publishes, not that it works on the
target system. Mutable documentation was accessed 2026-12-02; code evidence below
is pinned where material.

- **S1:** [Ubiquiti: Get all speakers](https://developer.ui.com/protect/v7.1.77/get-v1speakers).
- **S2:** [Ubiquiti: Create talkback session for camera](https://developer.ui.com/protect/v7.0.104/post-v1camerasidtalkback-session);
  response schema includes URL, codec, sample rate, and bits per sample.
- **S3:** [Community Protect audio investigation](https://github.com/pueblokc/unifi-protect-audio-control/blob/af03504f1e352ddeb19b3ffbacc47292d4f375c6/README.md);
  Protect 7.1.x observations, including the garbling warning, not official support.
- **S4:** [Community WebSocket sender](https://github.com/pueblokc/unifi-protect-audio-control/blob/af03504f1e352ddeb19b3ffbacc47292d4f375c6/examples/talkback_stream.py).
- **S5:** [gen2brain/aac-go documentation](https://github.com/gen2brain/aac-go)
  and [CGO encoder package](https://pkg.go.dev/github.com/gen2brain/aac-go/aacenc).
- **S6:** [tphakala/go-aac](https://github.com/tphakala/go-aac/blob/7e55138accd6b58e57da84f0b6577da5485f6e60/README.md).
- **S7:** [FDK-derived AAC package](https://github.com/daniel-sullivan/go-mediatoolkit/blob/25d6556fb656c1bfabe3cdb73fa0aa854f22286b/libraries/aac/README.md),
  [CGO-free routing](https://github.com/daniel-sullivan/go-mediatoolkit/blob/25d6556fb656c1bfabe3cdb73fa0aa854f22286b/libraries/aac/encoder_native.go),
  [native encoder](https://github.com/daniel-sullivan/go-mediatoolkit/blob/25d6556fb656c1bfabe3cdb73fa0aa854f22286b/libraries/aac/internal/nativeaac/aacenc_encoder.go),
  [native gate test](https://github.com/daniel-sullivan/go-mediatoolkit/blob/25d6556fb656c1bfabe3cdb73fa0aa854f22286b/libraries/aac/native_encode_gate_test.go),
  and [module manifest](https://github.com/daniel-sullivan/go-mediatoolkit/blob/25d6556fb656c1bfabe3cdb73fa0aa854f22286b/go.mod).
- **S8:** [FDK license text](https://github.com/daniel-sullivan/go-mediatoolkit/blob/25d6556fb656c1bfabe3cdb73fa0aa854f22286b/libraries/aac/libfdk/COPYING);
  read together with, not replaced by, the repository's licensing summary.
- **S9:** [Ubiquiti: SIP interoperability and Talk third-party device setup](https://help.ui.com/hc/en-us/articles/31504711305879-Configuring-Third-Party-SIP-Server-with-UniFi-Access).
- **S10:** [Diago](https://github.com/emiago/diago) and [sipgo](https://github.com/emiago/sipgo).
- **S11:** [coder/websocket](https://github.com/coder/websocket).
- **S12:** [YAML organization-maintained Go YAML documentation](https://github.com/go-yaml-in/yaml).
- **S13:** [qrtc FDK bindings](https://github.com/qrtc/fdk-aac-go/blob/main/enc.go).
- **S14:** [VisualOn wrapper's global handle](https://github.com/gen2brain/aac-go/blob/master/aacenc/aacenc.go)
  and [short-read handling](https://github.com/gen2brain/aac-go/blob/master/encode.go).
- **S15:** [go-astiav FFmpeg bindings](https://github.com/asticode/go-astiav).
- **S16:** [FFmpeg downloads](https://ffmpeg.org/download.html),
  [binary build provider](https://github.com/FFmpeg-Builds/FFmpeg-Builds),
  and [FFmpeg license guidance](https://ffmpeg.org/legal.html).
