# Verification

## Single-Horn Diagnostic Matrix: 2026-12-08

The owner selected eight explicit AAC comparisons: 64/48 kbps, startup preload
off/on, and immediate/400 ms delayed initial sending. The normal single-tone
path remains unchanged. Each configuration runs at most once; Stop, request
cancellation, the 50-second ceiling and lost authentication stop later cases.
The report contains all eight entries, with explicit failures/skips and
allowlisted metadata/status/timing fields, not proof of audible playback.

Executed on Windows amd64 with the existing native FFmpeg 9.1:

- `go test -short -count=1 ./internal/audio ./internal/protect ./internal/web`:
  passed, including actual 48/64 kbps encoding, eight distinct TLS/WebSocket
  fixture cases, authentication termination and report sanitization.
- `go test -short -count=1 ./internal/web -run
  'TestMatrix|TestToneGuardsAndStop'`: passed after final Stop/report-invalidation
  changes. Fixtures confirm Stop during encoding prevents every audio session,
  downloads make no Protect requests, and successful saves clear the report.
- `npm exec -- playwright test --project=chromium --grep
  'matrix nested form|tone test requires confirmation|sanitized diagnostics copy'`:
  three passed. The nested batch form displays case/frame progress and keeps
  Stop available; existing single-tone and clipboard error behavior passed.
- `node --check internal/web/static/app.js`, `npm run contracts:check`,
  `git diff --check`, and `make docs`: passed.

Initial focused runs caught a misplaced test declaration and changed legacy
progress callback ordering; both were corrected. A fixture initially closed
during the ten-frame preload before a close code was observable; it now consumes
the preload before closing. The report retains null for unobserved close status
rather than inventing a peer-sent code.

Bare `make check` initially failed because `make` was absent from PATH. The
existing compiler bundle supplies GNU `mingw32-make.exe`; full validation passed
through that executable, with the installed compiler/FFmpeg on PATH and
`GOFLAGS='-p=1 -timeout=20m'`: vet, race tests across all six Go packages,
formatting/build, 14 Node tests, six HTTP tests, all 56 browser tests across four
projects, assets and contracts. The final small Stop/report-invalidation changes
were also covered by the focused web test command above.
No dependency, Docker, workflow or publishing surface changed; security,
workflow and container checks were not run. No live matrix or physical Stop
verification, hosted CI, merge or dev-image publication is claimed.

## Prototype CI Profile: 2026-12-08

Owner decision: basic Go-only automatic CI on Linux amd64 while talk2horn is a
pre-0.1 prototype. Keep deeper tests and full targets intact, with explicit
manual `full_validation=true` opt-in and unchanged full release readiness.
The profile is explicit, not inferred from inherited template version markers.
Protected gates, read-only validation and dev image build/smoke/scan/attestation
remain. Restore expanded automatic validation before the first talk2horn 0.1
release.

Executed on Windows amd64 with `GOFLAGS='-p=1 -timeout=20m'` and GNU Make:

- `make check-prototype`: passed short Go tests across all six packages and
  the CGO-disabled build.
- `make check-workflows check-security`: passed workflow policy/actionlint,
  npm audit (zero vulnerabilities) and govulncheck (no vulnerabilities found).
- `node --test tests/unit/tooling.test.js`: passed all 13 tooling tests.
- `npm run contracts:check`: passed all three contract structure checks.
- `go test -short -count=1 -v ./internal/protect ./internal/audio -run
  'TestTalkbackFramesAndCancellation|TestTalkbackHandshakeLifetime|TestSlowWriteDoesNotCauseBurst|TestStartupBufferShortStreamAndCancellation|TestLongTonePacing|TestFFmpegToneLevelAndEnvelope'`:
  passed with all six selected tests explicitly skipped.
- `make docs` with Hugo on PATH and `git diff --check`: passed.

Real-time transport/startup pacing, delayed handshake and external FFmpeg
integration tests are deferred in short mode; assertions and production timing
limits are unchanged. Playwright and full `make check` were intentionally not
run for this CI-profile change. Hosted Linux execution, protected merge and
image publication are not established by these local checks.

The first hosted prototype run failed before the reusable checks started.
PR events lack manual input values; boolean comparisons now prevent empty
values from being forwarded to reusable boolean inputs. The protected CI gate
failed rather than accepting the missing checks. Exact-head rerun is required.

## Cookie-Only Session Compatibility: 2026-12-08

The operator's buffered/unbuffered attempts closed after arming at roughly
29.3 ms (10 frames), 63.7 ms (2 frames), and 60.9 ms (11 frames).
Test lengths differed, but none reached the existing 900 ms warm-up interval.
Ten-frame preloading alone did not prevent the early close.

Only token POST 404 after successful bootstrap now selects session TOKEN cookie
plus Origin and the speaker query, without a token query or X-Token header.
This matches the pinned reference's session handshake, not verified compatibility
with the operator's firmware. Minted-token authentication, audio format, pacing,
optional startup buffering, cancellation and no-replay behavior are unchanged.

Executed on Windows amd64:

- `go test -race -p 1 -count=1 .\internal\protect .\internal\web -run
  'TestTalkbackToken|TestTalkbackCancellationAfterAuthorizationHeaders|TestToneGuardsAndStop'`:
  passed. Cookie-only fixtures assert exact query/Origin, absence of token/CSRF
  headers and unrelated cookies, session rotation, expiry and no replay.
- `npm run test:e2e -- --grep 'tone test requires confirmation'`: passed across
  all four browser projects with the updated compatibility notice.
- A broader focused run also included existing real-time pacing; its buffered
  case failed at 290 ms scheduling drift. The isolated auth checks above passed.
- `GOMAXPROCS=2 GOFLAGS='-p=1 -timeout=20m' make check` with FFmpeg on PATH:
  first run passed all Go tests, then failed formatting in the edited header map.
  Formatted that file. The rerun hit existing complete/buffered pacing drift
  guards at 252/274 ms; stopped the already-failed run while web tests were still
  pending. No timing thresholds or pacing implementation were changed.
- `GOMAXPROCS=2 GOFLAGS='-p=1 -timeout=20m' go build ./...`: passed.
- `GOMAXPROCS=2 GOFLAGS='-p=1 -timeout=20m' make test-js test-e2e check-assets
  check-contracts`: passed, including 14 Node, 6 HTTP and 52 browser tests.
- `make docs` with Hugo on PATH, formatting check and `git diff --check`: passed.

Workflow/security/container commands were not run locally; those surfaces and
dependencies are unchanged. Hosted full validation is pending at this point.
No live cookie-only playback or physical Stop verification is claimed.

The first hosted run failed on the unchanged musl source-download connection
timeout and the earlier diagnostic keyboard fixture. A failed-job rerun passed
the container but reproduced native navigation in that fixture. It pressed Enter
after insertion but before htmx's settle tasks installed form handlers.
The fixture now makes that interval observable with a 200 ms settle delay and
waits for the workspace's public settling class to clear before keyboard input.
No production behavior or keyboard/disabled/error assertions were weakened.
`npm run test:smoke -- --grep 'audio-format diagnostic'` failed without the
readiness guard, reproducing the same navigation error.
`npm run test:e2e -- --grep 'audio-format diagnostic' --repeat-each 5` passed
all 20 cases with the guard. The next hosted run failed on macOS Intel real-time
pacing tests. The subsequent owner-selected prototype exception above replaces
full automatic validation; only one automatic review is requested for this PR.

## Opt-In Startup Buffer Experiment: 2026-12-08

The operator's live descriptor reported HTTP 200, AAC, 24 kHz, mono, serverudp,
port 7004 and 16-bit sample depth. This confirms the reported NVR-facing format,
not successful WebSocket authorization, AAC decoding or physical playback.

Added an explicit off-by-default per-test checkbox to preload up to ten existing
leading frames immediately, then resume normal monotonic pacing. Baseline
startup, codec, authentication and device settings remain unchanged. Each frame
is a separate binary message, with the same write/cancellation bounds. Final
closure accounts for queued startup audio before the existing 300 ms drain.
The selected choice is retained on results and identified in attempt logs.

Executed on Windows amd64:

- `go test -race -p 1 -count=1 .\internal\protect .\internal\web -run
  'TestTalkback|TestStartupBuffer|TestSlowWrite|TestToneGuardsAndStop'`: passed.
  The first attempt failed to compile because the new regression test lacked
  its errors import; corrected before subsequent validation.
- `GOMAXPROCS=2 go test -race -p 1 .\internal\protect -run
  'TestTalkbackFramesAndCancellation/buffered|TestStartupBufferShortStreamAndCancellation|TestSlowWriteDoesNotCauseBurst'
  -count=10`: passed. Requires ten complete messages within the 100 ms startup
  fixture deadline, paced remaining frames, queued-duration/final-drain
  preservation, short-stream ordering, cancellation and no hitch catch-up.
- `npm run test:e2e -- --grep 'tone test requires confirmation'`: passed in all
  four desktop/mobile projects, including default-unchecked state and submitted
  opt-in alongside existing explicit sound consent, errors and Stop.
- `GOFLAGS='-p=1 -timeout=20m' make check`: failed in the existing unbuffered
  complete-stream case, at 261 ms cumulative scheduling drift. Vet and the other
  Go packages passed. Limits and baseline timing assertions were not weakened.
  A ten-repeat mixed baseline/buffered run with `GOMAXPROCS=2` also failed once
  in the baseline at 253 ms; the isolated experimental repeat above passed.
- `GOMAXPROCS=2 go build ./...`: passed.
- `GOMAXPROCS=2 GOFLAGS='-p=1 -timeout=20m' make test-js test-e2e check-assets
  check-contracts`: passed: 14 Node tests, 6 HTTP tests, 52 browser tests, assets
  and contract structure.
- `make docs` with Hugo on PATH, and `git diff --check`: passed.

Workflow/security/container commands were not run locally because their surfaces
and dependencies are unchanged. Hosted exact-head validation is pending at this
point. No live buffered test, audible playback or physical Stop is claimed.

## Read-Only Audio-Format Diagnostics: 2026-12-08

The operator's post-pre-roll hardware test sent two frames and then received an
empty close frame about 65 ms after opening. Immediate transmission worked, but
did not resolve playback. Actual descriptor format and native stream startup
remain unknown; this is not evidence that a codec or buffering change is needed.

Added an owner-selected explicit no-sound descriptor check using the existing
Protect REST session. It reports HTTP status and bounded allowlisted fields,
without opening a stream, encoding audio, refreshing sign-in or changing settings.
Missing fields remain not reported. Failed responses never supply fallback
metadata; 401/403 requires explicit sign-in. Results are transient, generation
guarded and excluded from cached inventory exports.

Executed on Windows amd64:

- `go test -race -p 1 -count=1 ./internal/protect ./internal/web -run
  'TestReadTalkbackDescriptor|TestAudioDescriptor|TestBootstrapAndRestart'`:
  passed, including exact size limits, partial format, status/error redaction,
  session reuse/no replay, cancellation after headers, CSRF, eligible selection,
  operation exclusion and replaced-client result suppression.
- `npm run test:e2e -- --grep 'audio-format diagnostic'`: passed in Chromium,
  Firefox, WebKit and mobile Chromium; explicit keyboard action, pending button,
  visible failed response and retry, without audio requests.
- `GOFLAGS='-p=1 -timeout=20m' make check`: passed with FFmpeg on PATH: vet,
  race-enabled Go tests, formatting/build, 14 Node tests, 6 HTTP tests,
  52 desktop/mobile browser tests, assets and contract structure checks.
- `make docs`: passed with Hugo on PATH.
- `git diff --check`: passed.

Workflow/security/container commands were not rerun; their configuration and
dependencies are unchanged. Hosted validation remains pending at this point.
No live descriptor GET, Protect 7.3.74 endpoint support, horn playback or
physical Stop was verified. Browser tests use local fixtures, not the operator's
signed-in browser; no further Computer Use was performed.

## Immediate Audio Pre-Roll: 2026-12-07

The operator's published-image logs confirm token POST 404, successful WebSocket
upgrade and an empty close frame about 120 ms later, before any audio was sent.
The operator reports cached speaker mode `talk`. This does not prove complete
authorization, device readiness or a server first-frame deadline.

Removed the 400 ms no-data wait after upgrade. The already-encoded 900 ms leading
silence now starts immediately; codec, authentication, frame pacing, volume,
mode and shutdown behavior are unchanged. This tests a startup-timing hypothesis,
not a confirmed hardware diagnosis.

Executed on Windows amd64:

- `go test ./internal/protect -run
  '^TestTalkbackFramesAndCancellation/startup$' -count=1`: failed before the
  production change, with the same missing-close-code error in about 120 ms.
  The fixture closes if no first binary ADTS frame arrives within 100 ms of
  upgrade. This reproduces a possible deadline failure, not the console's
  undisclosed behavior.

- `go test -race -p 1 -count=1 ./internal/protect ./internal/web -run
  'TestTalkback|TestSlowWrite|TestToneGuardsAndStop'`: passed after the change,
  covering immediate startup, framing, pacing, authorization, diagnostics,
  cancellation and withheld-payload shutdown.
- `go test -race ./internal/protect -run
  'TestTalkbackFramesAndCancellation/startup|TestTalkbackCloseDiagnostics|TestTalkbackUnexpectedMessageStopsPromptly|TestTalkbackToken404Compatibility'
  -count=20`: passed.
- `GOFLAGS='-p=1 -timeout=20m' make check`: passed with FFmpeg on PATH:
  vet, race-enabled Go tests, formatting/build, 14 Node tests, 6 HTTP tests,
  48 desktop/mobile browser tests, assets and contract structure checks.
- `make docs`: passed with Hugo on PATH.
- `git diff --check`: passed.

The first post-change focused run exposed a fixture race: the unexpected-message
server closed immediately after sending text, potentially resetting the
connection when the client's first binary frame arrived. The fixture now keeps
reading until the client rejects the text and closes. It still requires the
specific unexpected-message error and prompt termination.
An immediate peer close can race a successful first write, so early-close
fixtures no longer assume zero sent frames; typed/redacted errors and a single
upgrade/no replay remain asserted.

Local workflow/security/container commands were not rerun: their configuration
and dependencies are unchanged. Hosted exact-head checks remain pending at this
point. No live console request, horn playback or physical Stop was verified.

## Audio Authorization 404 Compatibility And Attempt Logs: 2026-12-07

The operator reported an authorization HTTP 404 on the published token-minting
change. The old message did not identify bootstrap versus token POST, so the
specific failing endpoint is not established by that report. A missing token
endpoint is suspected because discovery had worked, not proven.

Added stage/status setup errors, correlated per-attempt logs and a visible,
pre-stream session-token path only for token POST 404 after successful
bootstrap. Other failed authorization responses do not fall back, and a failed
stream is never replayed. Restored Stop results also retain the compatibility
notice. Speaker settings, 24 kHz encoding, pacing and timeouts are unchanged.

Executed on Windows amd64:

- `go test -race -p 1 -count=1 ./internal/protect ./internal/web -run
  'TestTalkbackToken|TestTalkbackMints|TestTalkbackHandshakeLifetime|TestTalkbackCloseDiagnostics|TestToneGuardsAndStop'`:
  passed. Fixtures distinguish request stages/status, cover current/rotated/
  expired cookies on token 404, reject bootstrap 404 and other token failures,
  assert a single upgrade/no replay, and check log redaction, correlation,
  cancellation and live/final/Stop notices.
- `GOFLAGS='-p=1 -timeout=20m' make check`: failed in the existing real-time
  `TestTalkbackFramesAndCancellation/complete` receiver-arrival burst assertion.
  Earlier focused/isolated runs also hit its scheduling-drift bound. The full
  run passed all other Go packages, including the web logging/Stop tests, and
  completed vet. Pacing code, thresholds and these timing assertions were not
  weakened to conceal the failures. The same fixture had intermittent Windows
  timing failures during the previous slice.
- `make test-js test-e2e check-assets check-contracts docs`: passed with Hugo
  on PATH: 14 Node tests, 6 HTTP tests and 48 desktop/mobile browser tests,
  including the compatibility notice in live progress on all four projects.
- `go build ./...`: passed.
- `make check-security`: passed; npm audit and govulncheck found no vulnerabilities.
- `git diff --check`: passed.

Hosted exact-head/native/container checks remain pending at this point. No
live console request, horn playback or physical Stop behavior was verified.
The new logs are intended to distinguish the next actual device failure rather
than treating reference source or fixtures as a confirmed hardware fix.

The single automatic review found cancellation after HTTP 200 response headers
could lose its parent-context identity during bootstrap/token body reads.
Restored parent-context normalization while retaining typed stage/status.
Deterministic fixtures signal the first body read, rather than merely the server
header flush, before canceling at each stage. The first header-only signal raced
before the client had received headers and was corrected.
`go test -race -p 1 -count=1 ./internal/protect ./internal/web -run
'TestTalkbackCancellationAfterAuthorizationHeaders|TestTalkbackToken|TestTalkbackMints|TestTalkbackHandshakeLifetime|TestTalkbackCloseDiagnostics|TestToneGuardsAndStop'`
passed after this fix. The first hosted run passed all native Go jobs, including
Windows, and failed only the existing mobile MFA Cancel-button focus assertion.
No automatic re-review was requested; final-head hosted evidence remains pending.

## Protect Audio Token And Read-Only Mode Diagnostics: 2026-12-07

Inspected the authentication protocol in
[VoIP to Horns](https://github.com/YesTechie/voiptohorns-install/blob/f1c25ac18df09655add48502c6c1da913ff585ff/protect_discovery.py)
and its
[WebSocket setup](https://github.com/YesTechie/voiptohorns-install/blob/f1c25ac18df09655add48502c6c1da913ff585ff/talkback.py).
Independently implemented fresh Protect-token acquisition per explicit test and
query/X-Token/TOKEN authentication. Unlike that reference, authorization errors
are surfaced without a silent login-cookie fallback. Owner chose read-only
speaker-mode diagnostics and retained 24 kHz; no device settings are written.
The source comparison is not proof of hardware compatibility.

Executed on Windows amd64:

- `go test -race -p 1 -count=1 ./internal/protect ./internal/web -run
  'TestTalkback|TestSlowWrite|TestToneGuardsAndStop|TestProtect'`: passed.
- `go test -race -p 1 -count=1 ./internal/protect ./internal/web -run
  'TestTalkbackToken|TestTalkbackMints|TestProtect'`: passed, including distinct
  login/Protect tokens, URL encoding, per-attempt minting, malformed/oversized
  responses, 401/403 invalidation, refusal without replay/fallback, no redirects,
  redacted errors and cancellation during token acquisition.
- `GOFLAGS='-p=1 -timeout=20m' make check`: passed with FFmpeg on PATH, including
  Go vet/race/build checks, 14 Node tests, 6 HTTP tests, 48 desktop/mobile browser
  tests, assets and contract structure checks. Full Go tests also cover the
  reported/unknown cached mode in rendered diagnostics and sanitized exports.
- `make docs`: passed with Hugo on PATH.
- `make check-security`: passed; npm audit and govulncheck found no vulnerabilities.

Initial concurrent focused/full runs hit the existing short-stream pacing
limit under load. The first full run also exceeded Go's default 10-minute
package-test limit while running password hashing tests. The handshake-lifetime
fixture's old 50 ms REST timeout failed the new preflight; it now uses 3 seconds,
still shorter than its 3.25-second simulated WebSocket handshake. The final
serial full run passed without changing production timing or pacing bounds.

No live Protect request or physical playback was performed. Native Linux/macOS,
hosted checks and container validation were not run in this slice. Workflow and
container source surfaces are unchanged. This fix is not yet a confirmed
resolution of the operator's Protect 7.3.74 zero-frame closure.

## Reference-Compatible Talkback Handshake: 2026-12-07

The owner reported a zero-frame closure on Protect 7.3.74 even with native
talkback stopped and on another horn; native Protect talkback worked using the
same account. This is operator evidence, not an assistant hardware test.
Compared handshake/session behavior in
[horn-player](https://github.com/richard-callis/horn-player/blob/c5c4d260fc2df33c1403383aecb893bee445cd04/app/protect.py),
[protect-soundboard](https://github.com/pueblokc/protect-soundboard/blob/2ad7c1d569261a0ee742f3dda3ede91a527b603b/talkback.py)
and [rosnicka_pa](https://github.com/nashai42/rosnicka_pa/blob/0bb60b747dbb54bf34cd60f8877b27b35a13755d/talkback.py).
Aligned explicit TOKEN/Origin, omission of REST CSRF/unrelated cookies and the
streaming-client lifetime; use a 15-second dial bound. Retained no-replay,
non-burst pacing, TLS/redirect policy and transport-only shutdown. These sources
do not establish compatibility with the reported Protect version.

On Windows amd64:

- `go test -race -count=1 ./internal/protect ./internal/web -run
  'TestTalkback|TestSlowWrite|TestToneGuardsAndStop'`: passed, including a
  simulated 3.25-second handshake independent of the REST timeout, cancellation
  during connection setup, exact authentication headers and missing-cookie
  rejection before dialing.
- `make check`: passed with FFmpeg on PATH, including Go vet/race/build checks,
  14 Node unit tests, 6 HTTP tests and 48 desktop/mobile browser tests.
- `make check-security`: passed; npm audit and govulncheck reported no
  vulnerabilities.
- `make docs`: passed with Hugo on PATH.

These are simulated-console checks, not a confirmed fix or proof of horn
playback. Hosted exact-head and container checks and a physical retry remain
pending.

## Talkback Close Diagnostics: 2026-12-07

On Windows amd64, `go test -race -count=1 ./internal/web ./internal/protect
-run 'TestToneGuardsAndStop|TestTalkbackCloseDiagnostics|TestTalkbackUnexpectedMessageStopsPromptly'`
passed. TLS/WebSocket fixtures covered immediate and mid-stream closes, frame
counts, numeric codes, abrupt disconnection and redaction of peer close reasons.
`make docs` passed with Hugo; `make check` passed with FFmpeg on PATH, including
Go race tests, 14 Node unit tests, 6 HTTP tests and 48 browser tests.

These are simulated closures, not a diagnosis of the reported console or proof
of horn playback. Hosted checks and a physical-device retry remain pending.
The single automatic review found that an empty close frame is represented by
the WebSocket library's 1005 sentinel, not a peer-sent code. The diagnostic
now treats it as unavailable; the focused race command above passed again with
an empty-frame fixture. No additional automated review was requested.

## Tone Transmission Progress: 2026-12-07

On Windows amd64, `go test -race -count=1 ./internal/web ./internal/protect
-run 'TestToneGuardsAndStop|TestTalkbackFramesAndCancellation'` passed,
including authenticated fixture WebSocket writes, live frame counts and Stop.
The focused Chromium tone-flow and resumed-monitoring tests passed, including
polling failure/recovery and estimated silence/tone phases. An initial browser
fixture used an impossible frame count for its selected duration; it was
corrected before the passing run. `make docs` and the final `make check` passed;
48 browser tests covered Chromium, Firefox, WebKit and mobile Chromium, including
polling cleanup and an unknown outcome after a failed test request.

These are simulated transmission and browser checks, not evidence that a
physical horn played or stopped sound. Source-phase boundaries are estimates;
encoder, network and device buffering can shift actual playback.

## Adjustable Tone: 2026-12-07

On Windows amd64 with FFmpeg on PATH, focused race tests checked input
validation, decoded silence and selected levels/durations up to 100% and
30 seconds, and existing transport behavior. A real-time, simulated
733-frame pacing test with 2 ms simulated writes passed in 34.05 seconds
using `TALK2HORN_LONG_AUDIO_TEST=1 go test -race -count=1 ./internal/protect
-run '^TestLongTonePacing$' -v`; it does not contact a horn. An earlier run
with a smaller drift allowance failed after 613 frames while other checks ran.
The allowance was increased and the test rerun alone.

`make check` initially failed the existing short-stream fixture at 253 ms
scheduling drift under load; a retry passed, including 40 browser tests.
The subsequent per-horn form-retention adjustment passed
`go test -race -count=1 ./internal/web -run '^TestToneGuardsAndStop$'`.
`make docs` and the focused Chromium tone-flow test passed. A final `make check`
after the form adjustment also passed. Hosted exact-head validation and actual
horn playback, acoustic level and maximum-duration operation remain unverified.

## Runtime Single-Horn Test Tone: 2026-12-04

PR #8 review/hosted follow-up: Copilot identified that embedded `bytes.Buffer`
exposed `ReadFrom`, bypassing the FFmpeg output limit, and that native archives
omitted the WebSocket license. The bounded writer now uses a private buffer,
with an `io.Copy` regression; the license is included in release archives.
`go test -race -count=1 ./internal/audio` passed, as did `make docs` and
`make check-workflows` after those fixes.

Hosted CI `47427623422` built the initial Debian FFmpeg image and passed its
restricted-runtime encoder/liveness smoke; its image scan failed on multiple
distribution vulnerabilities. No scanner policy was relaxed. The revised
image uses a minimal, static FFmpeg 9.1 source build in scratch, without network
or GPL/nonfree components, with source, LGPL notice, build recipe, and musl
source/notices bundled. Its build runs an encoder probe before packaging, and
the restricted-runtime probe remains in CI. The source archive SHA-256 is
`1a4d394ae63d190a526cd052eb4415c156b5c5e2df37efab41a7de0b8fde2433`.
The detached release signature verified using key fingerprint
`FCF986EA15E6E293A5644F10B4322F04D67658D8` downloaded from the official FFmpeg
site; GPG warned the key was not independently certified. Alpine's published
APKBUILD supplies the musl source SHA-512. These checks do not prove upstream
or statically linked C components vulnerability-free. Hosted validation of the
revised image and native archive configuration is pending; local Docker remains
unavailable.

Hosted CI `47826539993` passed on the minimal static FFmpeg image, including its
build-time encoder probe, restricted-container encoder/liveness smoke, image
scan and native platform matrix. Copilot's next review found `CloseRead` can
deadlock on an unexpected peer message and a slow successful write can induce a
catch-up burst. The session now uses a context-bound reader and explicitly
spreads frames after the previous write completes. `go test -race -count=1
./internal/protect -run 'TestTalkback|TestSlowWrite'` passed with added unexpected
message and 80 ms slow-write regressions; an initial misplaced test block failed
formatting and was moved to a separate test file before the passing run.
Exact-head hosted CI after this correction remains pending.

Hosted CI `47829130424` passed the preceding transport revision. A further
review identified that the library's graceful close may indefinitely drain a
withheld payload. The test now closes the underlying WebSocket transport after
the drain interval without a close handshake. A raw TLS WebSocket fixture sends
an incomplete data message and verifies prompt termination; the focused
`go test -race -count=1 ./internal/protect -run 'TestTalkback|TestSlowWrite'`
passed. The new fixture was initially inserted at the wrong scope and moved
before the passing run. Physical horn behavior with transport-only close remains
unverified; exact-head hosted CI and review are pending.

CI rerun `47832781005` failed the withheld-payload regression on the macOS
Intel runner because its 53-frame setup reached the sender's 250 ms scheduling
drift bound before the fixture sent the header. The stream-error fixture now
sends the withheld payload after two frames. A separate direct shutdown test
exercises a withheld payload without depending on sustained pacing. The focused
transport race command passed locally. Temporarily substituting the prior
graceful close caused the direct shutdown test to fail as expected; the
transport-only close was restored. The macOS result requires fresh verification.

Executed locally on native Windows amd64 with Go 1.27.4/GCC, Node 26.7.0
(not the declared CI Node 24), Hugo 0.169.0 and the previously verified
FFmpeg 9.1 development executable on the process-local PATH:

- `go test -race -count=1 ./internal/audio ./internal/protect -run
  'TestFrames|TestFFmpegTone|TestTalkback'`: the initial audio checks passed,
  but transport checks failed the original scheduling guard on this host.
  A misplaced handler block also caused an initial formatting failure and was
  moved to file scope.
- `go test -race -count=1 ./internal/protect -run '^TestTalkback'`: passed after
  bounded deadline correction replaced abort-on-first-hitch behavior.
  A later close-timeout regression initially exposed cancellation returning
  success during concurrent close; the final focused run passed after correction.
- `go test -race -count=1 ./internal/web -run
  'TestToneGuardsAndStop|TestMutationAndSessionBoundaries|TestDiscoveryUI'`:
  passed eligibility, confirmation, CSRF, cancellation and filter checks.
- `npm run test:e2e -- --grep "tone test"`: passed all four browser projects.
- `make check`: passed with FFmpeg available, including native decoded-signal
  tests, Go vet/race tests/format/build, 14 Node unit tests, 6 HTTP tests,
  40 browser tests, assets and 3 contract checks. The final close-timeout
  correction was subsequently verified by the focused transport run above.
- `make docs`: passed.
- `make check-security`: passed; npm audit and govulncheck found no vulnerabilities.
- `make check-workflows`: passed workflow policy and actionlint.
- `go run ./cmd/server -check-audio`: passed, producing 53 complete AAC-LC
  24 kHz mono ADTS frames without any Protect request.
- `make check-container`: attempted but blocked by the unavailable local Docker
  Linux engine. No local image build, Linux encoder run or image scan is claimed.

Decoded checks require peak amplitude between 0.004 and 0.0125, verify a 440 Hz
signal, gentle fades, leading/trailing silence and a bounded duration. TLS
fixtures verify cookie/origin/destination, one whole ADTS binary frame per
message, pacing without bursts, cancellation, close deadlines and refusal
without replay or console-body disclosure. Handler tests reject cameras,
unknown/unadopted devices, stale forms, missing confirmation, overlap and saves
during a test. Stop waits for bounded cleanup before rendering idle controls.
Browser tests use synthetic tone responses; no-JavaScript tone markup is checked
by handlers, not a complete browser-driven audio lifecycle.

No real account, console or horn was accessed. The packaged minimal FFmpeg build
differs from the native development encoder and requires hosted container
validation. Audible volume, firmware compatibility and actual horn playback
remain operator checks; transmission is not proof of sound. This slice is not
yet published in a dev image.

## Explicit Adoption Inventory Filter: 2026-12-04

Owner-selected behavior adds explicit Adopted: No to the existing Speaker: No
default filter. Unknown adoption/capability remains visible; connection state
does not determine visibility.

Executed locally on native Windows amd64:

- `go test -race -count=1 ./internal/web -run '^TestDiscoveryUI$'`: passed.
  The first run failed a new assertion that assumed diagnostic device order;
  the corrected assertion counts unadopted records independently of sorting.
- `make check`: passed Go vet/race tests/format/build, 14 Node unit tests,
  6 HTTP tests, 36 browser tests, embedded assets and 3 contract checks.
- `make docs`: passed with Hugo 0.169.0.

Handler regressions cover hiding unadopted entries with true/unknown speaker
flags, retaining adopted-but-disconnected entries and unknown adoption,
restoring hidden entries from cache without console requests, and retaining
them in sanitized diagnostics. The visibility filter is not a playback allowlist.
No real console or audio test was executed. Workflow, security and container
checks were not rerun; those surfaces and dependencies are unchanged. This slice
is not yet published in a dev image.

## PR #7 Clipboard Review Correction: 2026-12-04

Copilot review identified that awaiting diagnostics before calling `writeText`
loses Safari's clipboard user gesture. The click handler now calls `write`
immediately with a promise-backed plain-text `ClipboardItem`.

- `npm run test:e2e -- --grep "sanitized diagnostics"`: passed in all four
  browser projects. The clipboard mock rejects writes after the fetch response
  and reads the native ClipboardItem's resolved payload. An initial microtask
  gesture mock failed because microtasks can run between event listeners; it was
  replaced with the explicit response-order check.
- `make check`: passed, including all 36 browser tests.
- PR CI run `47408823319` passed on the preceding feature head, including native
  platform and container checks. The review correction awaits fresh hosted CI.

Real operator clipboard permission behavior remains untested. Download remains
available when browser capabilities, permissions or transport prevent copying.

## Device Labels And Sanitized Diagnostics: 2026-12-04

Executed locally on native Windows amd64 with Go 1.27.4/GCC, Node 26.7.0
(not the declared CI Node 24), and Hugo 0.169.0:

- `go test -race -count=1 ./internal/protect ./internal/web -run
  'TestDeviceDisplayName|TestDiscoveryUI|TestTLSRedirectAndDocumentFailures'`:
  passed focused label/handler checks.
- `npm run test:e2e -- --grep "sanitized diagnostics"`: passed across all four
  browser projects after correcting initial click-handler registration. The
  initial run failed because that handler was incorrectly nested inside a
  request-error handler.
- `make check`: passed Go vet/race tests/format/build, 14 Node unit tests,
  6 HTTP tests, 36 browser tests, embedded assets and 3 contract checks.
- `make docs`: passed.
- `make check-security`: passed; npm audit and govulncheck found no vulnerabilities.

Fixtures verify generated labels for missing/blank names, authenticated
read-only exports, all cached devices including hidden ones, null/false/true
speaker flags, empty array output, connection-reset invalidation, and omission
of names, IDs, MACs, addresses, account credentials and fixture keys. Download
does not issue console requests. Browser tests simulate clipboard availability
and HTTP failure; real clipboard permissions on the operator's deployment
remain untested.

The inspected public [uiprotect NVR model](https://github.com/uilibs/uiprotect/blob/main/src/uiprotect/data/nvr.py)
identifies `version` as the Protect application version. Exported firmware
remains explicitly "reported firmware", not verified UniFi OS version.
Missing metadata stays unavailable; no speculative name-field aliases are used.
No real account/console/horn was accessed. Workflow/container checks were not run
locally because those surfaces and dependencies are unchanged. Both feature
slices await PR validation and dev publication.

## Protect Sign-In Dialog And Inventory Filter: 2026-12-04

Executed locally on native Windows amd64 with Go 1.27.4/GCC, Node 26.7.0
(not the declared CI Node 24), and Hugo 0.169.0:

- `go test -race -count=1 ./internal/web -run
  'TestDiscoveryRejectsOverlapAndReplacedClientOutcomes|TestAuthenticatorVerificationUI'`:
  passed after correcting the migrated in-flight fixture to block inventory
  rather than the login branch. The first broader focused run failed that
  fixture; the completed full suite passed.
- `npm run test:e2e -- --grep "Protect sign-in"`: passed in all four browser
  projects. An initial backward-tab expectation failed; the corrected regression
  checks autofocus, forward keyboard navigation, Escape, reopening, in-dialog
  errors, clearing canceled/submitted codes, and successful dialog removal.
- `make check`: passed Go vet/race tests/format/build, 14 Node unit tests,
  6 HTTP tests, 32 browser tests, embedded assets and 3 contract checks.
- `make docs`: passed.
- `make check-security`: passed; npm audit and govulncheck found no vulnerabilities.

HTTPS fixtures verify sign-in does not read inventory, discovery does not perform
initial sign-in or submit codes, and generation/concurrency/privacy protections
remain effective. Filtering fixtures hide explicit false flags (even on a horn
model), retain true/unknown flags, restore hidden devices from the cache, and
distinguish fully filtered inventory from an empty response. Allowlisted
diagnostics preserve missing/false distinctions and exclude a fixture key.
Browser sign-in tests use synthetic responses; filter tests use actual local
handler responses. Go handler tests inspect full-page verification markup;
existing browser tests cover no-JavaScript settings forms, not a complete
browser-driven no-JavaScript MFA lifecycle.

The owner separately reported successful console login/discovery and supplied an
inventory screenshot before this slice. That is operator-reported evidence, not
an account/hardware check executed here. No real account, console or horn was
accessed for this change. Paging, camera audio, model allowlists and cross-device
audio sync remain unimplemented. Workflow/container checks were not run locally;
their configuration and dependencies are unchanged. This feature slice is not
yet the published dev image.

## UniFi Authenticator Sign-In: 2026-12-04

Executed locally on native Windows amd64 with Go 1.27.4/GCC, Node 26.7.0
(not the declared CI Node 24), and Hugo 0.169.0:

- `go test -race -count=1 ./internal/protect ./internal/web -run
  'TestAuthenticator|TestLoginFailureGuidance|TestDiscoveryAndBoundedReauthentication|TestDiscoveryUI'`:
  passed.
- `make check`: passed Go vet/race tests/format/build, 14 Node unit tests,
  6 HTTP tests, 28 browser tests, embedded-asset verification and 3 contract
  structure checks.
- `make docs`: passed.
- `make check-security`: passed; npm audit and govulncheck found no vulnerabilities.
- Simulated HTTPS consoles cover the HTTP 499 challenge, six-digit validation,
  rejected/current codes, challenge CSRF headers, successful discovery, expired
  sessions, and no automatic replay of a consumed code.
- Handler tests cover the verification UI, empty code fields, unchanged settings,
  absence of codes/secrets in logs, and rejection of the sixth submission within
  one minute. Browser tests simulate challenge/rate-limit fragments across
  Chromium, Firefox, WebKit and mobile Chromium, including cleared code fields
  and narrow-screen layout.
- After PR #6 review, `go test -race -count=1 ./internal/web -run
  'TestAuthenticator|TestDiscovery'`, `make check`, `make docs`, and
  `make check-security` passed again. Regression fixtures reject stale or
  unbound verification forms before contacting a replacement console, reject
  overlapping discovery requests, and discard both inventory and MFA outcomes
  from superseded clients after identical saves or changes away and back.
  Browser tests also check that the connection generation is submitted with
  each discovery/verification form.
- After the second review, `go test -race -count=1 ./internal/protect
  ./internal/web -run 'TestAuthenticator|TestDiscovery'` passed, as did
  `npm run test:e2e -- --grep "MFA challenge"` across all four browser projects.
  The first browser run failed because the synthetic fragment omitted the
  production network-error container; correcting that fixture made the
  network-failure/code-clearing regression pass. `make check`, `make docs`,
  and `make check-security` then passed again. Handler fixtures verify that
  successful MFA followed by HTTP 500 or malformed inventory clears the code
  requirement and permits repeated code-free inventory retries without another
  login or exhausting the verification allowance.

No actual UniFi account, authenticator, Fabric-managed console or horn was
accessed. Successful simulated challenges do not establish firmware/IdP policy
compatibility. Federated redirects, push/passkey challenges and hosted OAuth
are not implemented. This feature branch is not yet a published dev image.
Workflow/container checks were not run locally; their configuration and
dependencies are unchanged.

## Local Console Detection And Authentication Investigation: 2026-12-04

Executed locally before merge on native Windows amd64 with Go 1.27.4, GCC,
Node 26.7.0, and Hugo 0.169.0. Node 24 remains the declared/CI toolchain,
not this run.

- `go test -race ./internal/protect ./internal/web`: passed.
- `make check`: passed Go vet/race tests/format/build, 14 Node unit tests,
  6 HTTP tests, 24 browser tests, embedded-asset verification and 3 contract
  structure checks.
- `make docs`: passed.
- After PR review corrected multicast routing, `go test -race -count=1
  ./internal/protect`, `make check`, `make check-security`, and `make docs`
  passed again. npm audit and govulncheck found no vulnerabilities.
- Multihomed-interface fixtures verify a multicast target for each eligible
  interface and deduplicated broadcast targets within each interface. The send
  path explicitly selects the multicast interface using pinned
  `golang.org/x/net/ipv4`; actual multihomed hardware routing is unverified.
- Protocol fixtures cover candidate models, untrusted names, malformed lengths,
  unknown fields, and invalid sources. A loopback-only UDP simulation checks
  the probe and rejection of non-LAN sources; it is not a real console test.
- Browser tests simulate the discovery response and verify htmx field
  preservation, explicit address selection and non-persistence. Go handler tests
  cover authentication/CSRF, escaped candidate names, visible socket errors and
  rejection of overlapping searches.
- Official Protect v7.4.114 OpenAPI/endpoint documentation was inspected for
  key authorization and speaker/talkback coverage. Source findings and limits
  are recorded in [the implementation plan](implementation-plan.md).

No LAN discovery probe was sent from this shared development machine; tests
used only loopback or synthetic data. No actual console, API key, MFA flow, horn,
or physical audio was tested. Multi-console management and API-key pairing are
not implemented. Workflow/container checks were not run locally for this slice;
workflow, packaging and container configuration were not changed. The review
fix adds pinned Go networking dependencies, covered by the security checks.
Hosted PR validation evidence is recorded in
[PR #5](https://github.com/Depth8064/talk2horn/pull/5).
No new image has been published for this slice.

## talk2horn Web Setup: 2026-12-02

Executed locally on native Windows amd64 with Go 1.27.4, GCC, Node 26.7.0,
Playwright 1.65.0, htmx 2.0.11, and checksum-verified Hugo 0.169.0.
Node 24 remains the declared/CI toolchain; this local run is not Node 24 evidence.
GNU Make was invoked as the installed `mingw32-make.exe`, using Git Bash.

- `make check`: passed vet, race-enabled tests in all five Go packages,
  formatting, build, 14 Node unit tests, 6 HTTP tests, 20 browser tests,
  embedded-asset verification, and all 3 contract structure checks.
- Browser projects: Chromium, Firefox, WebKit, and mobile Chromium emulation;
  settings forms also passed with JavaScript disabled.
- `make check-workflows`: workflow policy and actionlint passed.
- `make check-security`: npm audit and govulncheck reported no vulnerabilities.
- `make docs`: passed. The contract-inclusive Hugo build also passed.
- `docker compose config --quiet`: passed with test-only bootstrap input.
- Desktop and 390px mobile layouts inspected in a real browser. Initial login,
  forced password replacement, and sign-in with the replacement after process
  restart were exercised against isolated test settings.
- Go tests use simulated HTTPS consoles for cookies/CSRF, speaker/camera/chime
  discovery, TLS opt-in, redirects, malformed responses, and bounded refresh.
  Auth/settings tests cover restart persistence, old-environment non-reset,
  session invalidation, mutation protection, and secret/rendering boundaries.
- A race-enabled run exposed a lifecycle test timing issue: expensive bootstrap
  hashing was inside its shutdown timer. The fixture now initializes credentials
  before that timer; the final full run passed.

`make check-container` was attempted but could not build or scan: Docker
Desktop's Linux engine was unavailable. Container runtime permissions/health
and image vulnerability results are therefore **not verified** for this change.
No native Linux/macOS feature run, hosted feature-branch CI, real Protect console,
physical horn, SIP registration, live audio, publication, or release was tested.
SIP, audio encoding, zone management, and playback are not implemented.

## Inherited Upstream Baseline

> Inherited upstream evidence: the records below describe `mstrhakr/go-template`,
> not verification of this new repository or of talk2horn. New local bootstrap
> checks and their limitations are recorded in
> [the implementation plan](implementation-plan.md#executed-local-verification).

Executed 2026-11-12 on Linux x64 in the development container, using the working
tree based on commit `87a8c94`. This records execution, not whole-contract approval.
GitHub settings were separately read back through the API. No release, image,
or documentation site was published during these checks.

## Executed Locally

- `make check`: passed Go vet/race tests/format/build, 10 Node unit tests,
  6 browserless API tests, 24 browser tests, asset verification, 2 contract checks.
- `make check-workflows`: workflow security policy and actionlint passed.
- `make check-security`: npm audit and govulncheck found no vulnerabilities.
- `make docs`: passed. Optional contracts-overlay build also passed; generated
  minified HTML had no unresolved Markdown source links.
- `goreleaser check`: passed.
- `goreleaser release --snapshot --clean --skip=publish`: packaged Linux/Windows
  x64 and macOS x64/ARM64 archives plus checksums. No real release tags created.
- `make check-container`: image built; isolated digest-pinned Trivy scan reported
  zero vulnerabilities. The image's actual hardened-container health probe passed.
- Desktop Chromium 1440x900 and Pixel 7 emulation 412x839 screenshots inspected
  after a real htmx greeting update. The automated suite also exercised Firefox,
  WebKit, keyboard navigation, error recovery, escaped input and no-JS fallback.
- `git diff --check`: passed.

Tools: Go 1.27.4, Node 24.18.0, Playwright 1.65.0, htmx 2.0.11, Hugo 0.169.0,
GoReleaser 2.20.2, actionlint 1.7.12, govulncheck 1.9.0, Trivy 0.76.2.
Browser concurrency is capped at two: the initial unbounded local run exhausted
resources; rerunning the same assertions with bounded concurrency passed.

## Live Repository Readback

For `mstrhakr/go-template`: public template, Issues/private vulnerability reporting
enabled, Wiki/Discussions disabled, secret scanning and push protection enabled,
Dependabot alerts and automated security fixes enabled. Protected main requires
the GitHub Actions `CI gate`, PRs and linear history; no bypass actors. Repository
merge settings allow squash only. Version tags block update/deletion.

Actions default to read-only, allowlisted Actions require full SHA pins. Release
environment requires maintainer approval, protected-branch deployment and no admin
bypass; solo-maintainer self-review remains deliberately allowed. Development and
prerelease environments accept protected-branch deployments. Publishing variables
are false; release-approval setup acknowledgement is true. Docs/contracts
publication has not been enabled.

## Not Yet Verified

Native hosted Windows/macOS/architecture CI, GitHub CodeQL execution, full hosted
PR/release dispatch flow, real environment approvals, registry uploads, signing
and consumer-side attestation verification require the workflows to reach GitHub
and actually run. Cross-compilation, Linux WebKit and mobile emulation are not
native Windows/macOS/Safari/physical-device evidence. No claim is made that an
authorized workflow or upstream dependency cannot be compromised.

Template-created-repository setup has not been exercised on a second repository.
Release recovery/rollback and future persisted-data migrations have not been
tested. This starter has no database, authenticated operations or desktop UI.

## v0.1.0 Release Verification

Executed 2026-11-13 for release commit `b735e0c06ef9b003bac5eaebf8b935b938d72546`.
Release Please proposed v0.1.0; its release PR passed all 14 required hosted
checks across Linux, Windows, macOS ARM64/x64, browser, docs, container and
security jobs. The full normal-release workflow repeated those checks and
completed GoReleaser packaging, provenance, source-revision receipts, and the
maintainer-approved release-environment publication. The release is published,
not prerelease, at `v0.1.0`. Container publication remained disabled.

Downloaded all four release archives and verified `checksums.txt`. GitHub CLI
attestation verification succeeded for build provenance and the custom
source-revision receipt on every archive, enforcing the expected repository and
publication workflow. The receipt identifies release commit
`b735e0c06ef9b003bac5eaebf8b935b938d72546`. This proves artifact origin under
GitHub's Actions/Sigstore trust chain; it does not prove the source or workflow
is free from malicious behavior. The template's general setup helper still
needed a follow-up allowlist addition for the provenance action's nested
predicate pin; that correction is proposed separately and does not change the
already published v0.1.0 artifacts.