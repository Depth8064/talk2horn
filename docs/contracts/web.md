+++
title = 'Web Setup Contract'
weight = 4
+++
# WEB: Authenticated Setup And Protect Discovery

**Status:** Draft with individual owner decisions recorded; implementation defaults are not blanket owner approval.

## Purpose And Scope

Deliver a usable browser-first application incrementally. This slice covers
single-administrator authentication, durable Protect connection settings, and
read-only inventory and explicit, bounded single-horn audio tests. SIP, zones
and live audio are later work.

## Ownership

The owner chooses product behavior. Go owns authentication, persistence, Protect
requests, and escaped HTML. Self-hosted htmx enhances forms without replacing
full-page submission. Operators secure the deployment, data volume, and backups.

## Requirements

### WEB-001: Administrator Bootstrap

On a fresh data directory, require a deployment-provided bootstrap password,
provided by environment or a secret file. Use username `admin`. Require a
different password before accessing Protect settings or discovery. Persist only
a salted password hash, never the administrator plaintext password. Existing
administrator state takes precedence over the bootstrap value on restart.

### WEB-002: Session Boundary

Protect application pages and all mutations. Keep minimal `/healthz` liveness
public. Rotate sessions on sign-in and password replacement; replacement
invalidates all previous sessions. Logout invalidates the current session.
Use bounded, expiring server-side sessions, HttpOnly/SameSite cookies, mutation
tokens, cross-origin rejection, and bounded password-verification concurrency.
Do not trust forwarded client IP or protocol headers implicitly.

### WEB-003: Server-Side Settings

Persist settings in a private YAML file under the data directory. Never return
saved Protect passwords to the browser or include credentials/tokens in logs.
Leaving its password blank retains it only for the same host and username;
changing either requires explicitly supplying a password. Save changes through
a restricted temporary file, replacing the destination before updating memory.
Protect credentials remain recoverable plaintext on disk: volume access and
backups must be restricted. Run only one instance against a data directory.
Keep an explicit save-only action. Save and sign in first persists the connection,
then attempts password authentication; failure does not undo the saved settings.

### WEB-004: Read-Only Discovery

Test authentication and inventory through separate UI actions, not a required CLI.
Sign in from the connection panel before initial device discovery. Password and
authenticator sign-in must not fetch inventory; discovery must not forward codes.
Read `bootstrap.speakers`, `cameras`, and `chimes` when present. Distinguish an
empty collection, absent capability metadata, and a failed request. Display
device IDs, names, model/type, MAC, address, source collection and speaker flag.
Inventory membership is not proof of horn playback support.
By default hide devices whose reported speaker or adoption flag is explicitly
false. Retain devices with unknown or true flags on both fields, regardless of
collection, model or reported connection state. Offer Show all without discarding
the full cached inventory.
Preserve the chosen view through sign-in and discovery submissions. Distinguish
an empty inventory from a nonempty inventory entirely hidden by the filter.
Expose allowlisted per-device diagnostics: collection, model key, type, firmware,
reported adoption/connection flags and state. Absent metadata remains unknown;
do not expose raw bootstrap documents, account data, keys or session secrets.
This filter is not a paging allowlist. Camera paging is outside the current scope.
Prefer a nonblank reported device name; otherwise generate a clearly labeled
model plus short-ID fallback without inventing a name from unverified fields.
Offer an authenticated, read-only JSON diagnostics download and optional copy
action using the last successful cached inventory, including filtered devices.
Whitelist console model, Protect version, reported firmware and device
capability metadata. Report whether a usable name exists, not the name itself.
Omit device names/IDs/MACs/addresses, console names/addresses, account data and
session secrets. Preserve unknown booleans as null and an empty device list as
an array. Show the capture time; this is not a live connectivity check.
Clear diagnostics with saved connection changes. Clipboard failure is visible,
with a download alternative. Review sanitized metadata before sharing it.

Use a private cookie jar and bounded requests, reject redirects, and retry an
authenticated 401/403 at most once after reauthentication. Never arm talkback
or emit audio during discovery. Explain firmware/permission errors without
returning console bodies or secrets.
For a login HTTP 499, request a current six-digit authenticator code in the
connection sign-in UI, not the inventory form. Enhance the verification form as
a labeled native modal dialog with focus, cancellation and visible errors;
retain a usable ordinary form when JavaScript is unavailable. Support UniFi
account/password login as well as local accounts
where the console permits them. Submit the code only to the configured console;
never persist it, echo it, log it, or replay a consumed code during refresh.
Keep console sessions in memory. An expired session requiring MFA must visibly
request a fresh code rather than report a working authenticated connection.
Bind discovery forms to the saved connection generation and reject stale forms
before forwarding codes. Reject overlapping discoveries through outcome
publication, and ignore results from replaced clients, including identical saves.
Clear a submitted code once the browser has captured the request parameters,
even if the request later fails. An inventory failure after successful login
must preserve its error without requiring another code for the valid session.
Federated SSO, approval/push challenges, passkeys and API-key pairing are outside
this flow. Restrict verification attempts using the existing bounded login
limiter; five code submissions per minute is a proposed implementation default.

### WEB-005: Browser And Deployment Behavior

Retain escaped templates, local assets, CSP, keyboard support, mobile layout,
visible errors, and a usable no-JavaScript form path. Never imply paging works
in this slice. Provide durable writable data under a read-only container root.

### WEB-006: Local Console Detection

Offer an authenticated, CSRF-protected, user-triggered local console search.
Use bounded UniFi UDP discovery, not automatic subnet/port scanning. Present
untrusted replies as escaped candidate consoles, not verified Protect access.
Selecting an address populates the form without saving it or sending credentials.
Preserve manual entry. Explain that discovery runs from the server network and
may miss devices across Docker bridges, VLANs, or different locations.
Send multicast probes with an explicitly selected outgoing interface for each
eligible local IPv4 interface rather than relying on the OS default route.

Implementation bounds proposed for review: approximately three seconds, one
search at a time, at most 1,024 replies and 128 results. Surface socket errors
and incomplete results rather than reporting them as an empty successful scan.

### WEB-007: Explicit Single-Horn Test Tone

The AAC/WebSocket transport, token handshake and optional startup buffer described
below are historical for the single-tone control; WEB-013 supersedes those
parts. The eligibility, sound-safety, progress and cancellation requirements
continue to apply. AAC/WebSocket and startup-buffer experiments are retired
from the operator UI.

Require application authentication, CSRF, the current connection generation,
signed-in Protect access and an explicit sound confirmation. Select only an
adopted device from the cached speakers collection whose reported type is
AI Horn Speaker and whose speaker flag is not explicitly false. Unknown adoption
is insufficient for playback; inventory visibility is a separate policy.
Never play automatically during discovery, on GET, after authentication refresh
or in response to a failed test. No camera playback or alarm/volume/mode-setting writes.
Expose the cached reported speaker mode in device diagnostics and sanitized
exports; missing mode is unknown, not inferred. It is not a live transmission
indicator and does not change playback eligibility.

Generate the adjustable tone with a separately packaged FFmpeg process, using only
server-owned arguments. Native installs require FFmpeg on PATH. Encode and
validate before opening the private Protect talkback WebSocket. Bound process
time/output, session time and writes. For each explicitly requested test, use the
signed-in REST session to GET Protect bootstrap for current CSRF, then POST
`/proxy/protect/api/auth/token`. Require a nonempty, bounded, cookie-safe token;
send it in the WebSocket `token` query, `X-Token` header and TOKEN cookie, with
console Origin, without REST CSRF or unrelated cookies. If and only if bootstrap
succeeds and the token POST returns HTTP 404, use the current bounded,
cookie-safe session TOKEN only in the TOKEN cookie, with console Origin and
the speaker ID query. Do not include a `token` query or `X-Token` header in this
404 compatibility path; the minted-token handshake remains unchanged. Log a warning
and show the compatibility notice in live progress and the final result,
including failed/stopped results. This selects authentication before opening a
stream, not a replay after failure. Bootstrap failures, other token statuses,
redirects, malformed responses and transport failures stop before dialing.
A 401/403 requires explicit
sign-in and a new confirmed test. Never expose token-bearing URLs.
Errors identify bootstrap, token acquisition or WebSocket upgrade separately,
with numeric HTTP status when available. Assign each accepted test an in-memory
attempt number, shown on failures and in structured start/progress/result logs.
Log selected authentication mode, phase changes, frame count, elapsed time,
and raw numeric close status (documenting library sentinels separately from
peer-sent codes), not every frame or credentials, device
identifiers, remote bodies, close reasons or token-bearing URLs.
Use a separate HTTP client with the existing TLS and
no-redirect policy, without the REST client's whole-request timeout or cookie
jar. Missing session cookies require explicit sign-in before dialing.
Begin sending the already-encoded leading silence immediately after upgrade,
without an additional no-data arming delay. The 900 ms leading silence remains
the amplifier warm-up interval; opening the socket alone is not device readiness.
Send one complete AAC-LC ADTS frame per
binary message, at nominal 1024/24000-second monotonic deadlines.
After a scheduling hitch, shift remaining deadlines rather than burst catch-up
frames; abort if cumulative correction exceeds the bounded tolerance.
An explicitly selected, off-by-default startup-buffer experiment sends up to
ten initial frames immediately, then resumes those same pacing/hitch bounds.
No extra idle delay or automatic retry is introduced. Keep each frame a separate
binary message and preserve ordering, write bounds and cancellation during
preload. Account for queued initial audio before final drain/transport closure.
Retain the choice on the selected horn's result and identify it in safe attempt
logs. The startup preload is a bounded experiment, not established compatibility.
After the final drain, close the underlying WebSocket transport without waiting
for a peer close handshake, which may stall on an incomplete payload.
Do not expose console bodies, cookies, passwords or encoder stderr.
Proposed closure diagnostics: report the numeric close code when present and
the number of frames successfully written. Never expose the peer's close reason;
a code may suggest a cause but does not establish one.

Allow one nonqueued Protect operation at a time. Stop cancels encoding/streaming;
request cancellation and timeout also release the process/socket and reservation.
Reject connection saves during the test. Render success as transmission/session
completion, not proof of audible playback. A stopped horn may drain buffered audio.
Opening the private WebSocket arms a physical device; firmware compatibility and
actual loudness require operator verification.

For an active test, show the selected horn's server-reported preparation,
connection, arming, successful frame writes, draining and stopping states.
Display frame progress and an approximate leading-silence/tone/trailing-silence
indicator based on sent audio duration; 0% level is silence. The indicator is an
estimate of source content, not a claim of horn playback or audibility. Show a
local completed, stopped or failed result when available. Status access requires
application authentication, and polling failures must be visible without
claiming that the test stopped. The normal POST remains usable without JS.

Allow integer digital peak levels from 0% (silence) to 100% and tone durations
from 1 to 30 seconds; default to 1% and one second. Reject invalid inputs before
encoding or opening the horn. Higher digital levels can be loud and the operator
must check the area and start low.

Proposed implementation defaults: 440 Hz sine, 200 ms fades, 900 ms leading
silence, 300 ms trailing silence, 24 kHz mono AAC-LC at 64 kbps;
5-second encoder and 15-second dial bounds, 50-second total bound,
100 ms writes, and a cumulative scheduling correction limit of 250 ms plus
10 ms for each frame after the first 53. Hitches over 20 ms count toward that
limit; an individual hitch over 250 ms aborts. These constrain digital input,
not the device's acoustic output.
The HTTP response write timeout is 55 seconds to accommodate the bounded test.
Warn the operator to lower Protect volume and check the area before confirming.

### WEB-008: Explicit Read-Only Audio-Format Diagnostics

Offer a separate, clearly labeled no-sound audio-format check on eligible
adopted AI Horn Speaker cards. Require application authentication, CSRF,
current connection generation, cached eligible inventory and an existing
Protect sign-in. Use the signed-in REST client to GET
`/proxy/protect/api/talkback/speaker/<id>` on the configured console.
Never open a WebSocket, encode/play audio, mint an audio token, change device
settings or start/replay a diagnostic automatically during discovery or playback.
Share the nonqueued Protect-operation reservation; reject concurrent tests or
diagnostics, and discard results from replaced clients/connections.

Show the upstream HTTP status when received, and only validated codec,
sample rate, channel count, input transport, UDP port and sample depth.
Missing fields are explicitly not reported; failed/malformed responses
never become an assumed format. Report 404 as endpoint/device unavailability,
not proof of a codec or firmware requirement. A 401/403 invalidates the Protect
sign-in and requires explicit operator sign-in; do not refresh/retry implicitly.
Preserve TLS/no-redirect policy and cancellation. Never expose remote bodies,
tokens, cookies or token-bearing URLs in results or logs.

Render escaped results on the selected card in full pages and htmx fragments,
with visible errors and a usable no-JavaScript form. Keep this transient result
separate from cached discovery exports. Explain that it reports the NVR-facing
descriptor, not physical playback or necessarily the horn's native codec;
the audio-test encoder and device settings are unchanged.

Implementation defaults proposed for review: 12-second request context, the
existing REST client's 10-second timeout, a 16 KiB response bound, short ASCII
format labels, positive reported sample rate/channel count and valid port/depth.

### WEB-009: Explicit Single-Horn Diagnostic Matrix

Historical matrix behavior; retired from the operator UI by WEB-014.

Offer a separate confirmed batch beside the unchanged single-tone test. Use
WEB-007's eligible cached horn, authentication, CSRF, generation and shared
nonqueued-operation guards. The operator explicitly authorizes up to eight
sequential configurations: 64/48 kbps AAC-LC at 24 kHz mono, startup buffer
off/on, and immediate/400 ms delayed initial sending. This delay is an
experiment only, not a new single-test default. Use a one-second tone with the
selected integer 0–100% digital level (default 1%), existing pre-roll/fades,
one-second inter-case pauses and a 50-second total deadline. Stop and request
cancellation stop the entire batch; no later cases start. Do not refresh
authentication, retry a case, guess endpoints, or change horn settings. Stop
the remaining batch on lost authentication; other failed configurations may
continue as distinct explicitly authorized cases.

Read the bounded WEB-008 descriptor once and encode both bitrates before
opening audio sessions. Preserve descriptor failures as failures, not assumed
formats. Export eight case entries, including explicit skipped reasons after
encoding, cancellation/deadline or authentication failure. Include cached
allowlisted firmware/capabilities, TLS-verification choice, descriptor/status,
encoding time, case settings, observed authorization statuses, time to socket
open/first completed write, elapsed time after opening, frame counts,
write-interval bounds, setup stage/status and numeric close status when known.
Unavailable timing/close values are null; status zero means no response observed.
Counters describe local writes, not acknowledgments or physical playback.
Batch completion means all configurations were attempted, not that they worked.

Keep only the latest sanitized report in memory. Clear it on an accepted new
batch, a successful connection save or restart. Authenticated download/copy
must not contact Protect or rerun tests. Omit device/console names, IDs, MACs,
addresses, accounts, secrets, token-bearing URLs, arbitrary remote messages
and response bodies. Use escaped report rendering, visible copy/download
errors and an ordinary form/download path without JavaScript. Do not advertise
an unimplemented Opus/WebRTC configuration as a matrix case.

### WEB-010: Explicit Opus/RTP Matrix Extension

Historical matrix behavior; retired from the operator UI by WEB-014.

Historical decision and acceptance cases; superseded by WEB-011 for the active
matrix case selection, count and encoding settings.

Extend the active WEB-009 batch by appending one direct Opus/RTP case after all
eight AAC WebSocket cases. Preserve the AAC case order and settings. Require
both WEB-009's sound authorization and a distinct explicit acknowledgement that
Protect may leave the horn's talkback format selected as Opus. Do not attempt
an automatic format restore; its safe endpoint and prior-format semantics are
unverified. No retry or additional endpoint probing is allowed.

Pre-encode the single Opus tone before any audio stream is opened. Use 24 kHz
mono Opus at 48 kbps, 20 ms packets and a 48 kHz RTP timestamp clock. Negotiate
once through the documented-in-code Protect talkback endpoint and send
individual RTP/UDP packets to the returned destination only when its address
matches the selected horn's cached discovered IP. Pace at 20 ms, bound each
write and the full operation, and cancel with the existing Stop control. The
case is a direct RTP experiment, not WebRTC or DataChannel support.

Extend the versioned sanitized report with the codec/transport, Opus encoding
duration, RTP clock, packet duration/count, endpoint HTTP status, local
transport-ready timing, first/last write timing and interval bounds. Do not
export the negotiated address, port, endpoint body, device identifiers or
arbitrary remote messages. Local UDP writes and socket readiness do not prove
remote receipt or audible playback. Keep explicit skipped reasons and stop
remaining cases on lost authentication or cancellation.

#### Acceptance Cases

- The Opus case is ninth and runs only after all eight AAC cases; AAC case
  settings and order remain unchanged.
- Missing Opus acknowledgement or sound authorization opens no audio stream.
  The report explains the possible persistent codec selection and that no
  restore is attempted.
- Opus is encoded before the first AAC stream opens. The case makes one
  negotiation request, requires a valid returned RTP destination on the
  selected discovered horn IP, and sends paced 20 ms RTP/UDP packets with
  bounded writes and cancellation.
- Endpoint failures, auth loss and cancellation are explicit in the report;
  no later case runs after auth loss or cancellation. No destination address,
  port, arbitrary endpoint response or credential is exported.
- Progress identifies Opus packets separately from AAC frames. Reports
  distinguish local transport readiness and writes from horn acknowledgement
  or physical playback. The ordinary form remains usable without JavaScript.

### WEB-011: Mixed Transport and Bitrate Matrix

Historical matrix behavior; its active selection was superseded by WEB-012,
and the operator workflow was retired by WEB-014.

Replace the active nine-case batch with five distinct, sequential tests on
the same explicitly selected horn. First send AAC/WebSocket at 64 and 48 kbps
with no preload and no initial delay. Then send direct Opus/RTP at 24, 48 and
64 kbps target bitrates (constrained variable bitrate), 20 ms packets and a
48 kHz RTP clock. These are three separate
Opus negotiations and transmissions, not retries of a single configuration.
Encode both AAC and all three Opus variants before opening any stream. Use
one-second tones, 0–100% digital peak level, one-second pauses and the existing
50-second overall deadline. Preserve WEB-010's explicit sound and persistent
format-change acknowledgements, address validation, stop, redaction and
no-automatic-restore rules.

Version the report and identify each case's codec, transport, bitrate and
timings; identify encoding duration by codec and bitrate to avoid collisions.
Show Opus packet counts separately from AAC frames. Explain that direct
Opus/RTP is not WebRTC and that local writes are not playback confirmation.
On authentication loss, cancellation or deadline, skip remaining cases with
explicit reasons. Other configuration failures do not imply that different
configurations were attempted or succeeded.

#### Acceptance Cases

- The five cases occur in the specified order and contain the selected codecs,
  transports and bitrates; no AAC preload or delayed start is used.
- Each Opus bitrate is actually passed to the encoder and decodes as 24 kHz
  mono audio with 20 ms packets; encoding for each happens before any stream.
- The report includes all five cases, distinct codec/bitrate encoding timings,
  and only sanitized fields. Authentication loss or Stop skips later cases.
- Progress and the ordinary form show the updated total and identify direct
  Opus packets without claiming WebRTC or audible playback.

### WEB-012: WebRTC Matrix Experiment

Historical implementation and acceptance cases; retired from the operator UI
by WEB-014. Keep its observations as evidence for WEB-013's transport.

Add one explicitly confirmed Opus/WebRTC case before the five WEB-011 cases,
preserving their relative order and settings. Reuse the pre-encoded 48 kbps
Opus tone, the sound and possible format-change acknowledgements, one-second
pauses, 50-second batch deadline, cancellation, authentication and report
redaction rules. Bound the WebRTC case to 20 seconds. Do not retry it.

Use the signed-in console session to bootstrap a WebRTC peer, then negotiate
the selected horn's audio stream over the Protect data channels. Do not use
external STUN servers; accept remote ICE addresses only when they resolve from
the configured console. Report negotiation stages and observed bootstrap,
livestream and talkback HTTP statuses, without SDP, ICE candidates, session
identifiers, remote bodies or addresses. A 401/403 ends the remaining batch.
The owner's native capture produced audible playback despite a talkback 500;
therefore report a non-authentication talkback error while allowing the already
negotiated and bound audio track to be tested. Do not treat that status or
local writes as proof of physical playback.

#### Acceptance Cases

- The six-case report starts with Opus/WebRTC, then preserves the five WEB-011
  cases. Failed setup does not masquerade as transmission; authentication loss,
  Stop and deadline explicitly skip later cases.
- A simulated WebRTC peer receives Opus packets after real offer/answer and
  data-channel negotiation. HTTP 500 is retained in the report and does not
  by itself suppress an independently negotiated audio test.
- Candidate addresses are restricted to the configured console, no external
  STUN is used, and exported diagnostics exclude signaling or network secrets.
- Stop and timeout terminate the peer; cleanup attempts to remove the stream.
  Reports and progress describe local writes rather than audible playback.
- The versioned report distinguishes bounded bootstrap failure categories,
  answer receipt/application, candidate count, placeholder-channel state and
  numeric signaling close status without exposing arbitrary remote content.
- A malformed individual ICE candidate is counted and categorized in the
  report without aborting other candidates. End-of-candidates markers are
  accepted; applying a valid candidate that fails remains an explicit error.
  The console-only remote-address restriction remains unchanged.
- Trickle candidates in SDP attribute form (`a=candidate:`) are accepted as
  well as `candidate:` form, including before the answer is applied. This is
  an implementation compatibility case within the existing experiment, not a
  new owner decision or evidence of hardware support.
- Track selection accepts the exact livestream ID or the observed
  `audio-stream.` namespace followed by that ID, not arbitrary suffix matches.
  Offer failures report fixed categories rather than remote SDP or errors.
- Data-channel failures report fixed failure and channel categories and
  negotiation milestones, without including message contents or identifiers.
  Malformed input remains an error; incomplete frames are buffered within a
  bounded per-channel decoder until completed or the operation ends.
- A complete response header is processed before a following split body, so
  authentication errors stop the batch without waiting for that body.

### WEB-013: Adjustable Opus/WebRTC Single Tone

The owner requested on 2026-12-10 that the adjustable single-tone test match
the previously tested Opus/WebRTC transport. Replace the single-tone
AAC/WebSocket path and its startup-buffer control with the 48 kbps
constrained-VBR Opus encoder, 20 ms packets and WebRTC transport.
Preserve WEB-007's 0-100% level,
1-30 second tone duration, sound confirmation, eligibility, no automatic retry,
reservation, 50-second overall deadline and Stop. Require a separate explicit
acknowledgement that negotiation may leave the talkback format set to Opus;
no automatic restore is attempted. Reject stale startup-buffer submissions.

The single-tone test reports non-authentication talkback HTTP errors while
testing the independently negotiated track; authentication errors stop it.
Keep the console-only ICE restriction, no external STUN, bounded cleanup and
redaction rules from WEB-012. The single tone must have time to send its full
30-second setting within its 50-second overall bound. Progress uses 20 ms per
Opus packet.
Encoding is bounded to 10 seconds. Long-tone cumulative scheduling drift is
bounded by a two-second allowance plus ten milliseconds per additional packet
beyond the 110-packet one-second baseline; individual hitches over 250 ms still
abort and packets are not burst to catch up.

#### Acceptance Cases

- Both confirmations and valid level/duration are required before encoding or
  contacting Protect; stale, ineligible and overlapping requests remain blocked.
- Adjustable settings reach the 48 kbps Opus encoder and WebRTC
  transport, including the 1,560 packets for a 30-second tone plus silence.
- Stop cancels setup or transmission and releases the reservation. HTTP 401/403
  requires sign-in; HTTP 500 is visible even if local transmission succeeds.
- Status, logs and UI describe local transmission, not confirmed playback; no
  signaling contents, credentials, device IDs or remote bodies are exported.

### WEB-014: Retire Diagnostic Matrix And Simplify Tone UI

The owner requested on 2026-12-10 that the diagnostic matrix be removed and the
single-tone controls cleaned up. Remove the matrix form, case runner, report
export, status modes and routes. Retain one adjustable 48 kbps Opus/WebRTC tone
test with the WEB-013 protections and controls. Present level and duration
together; keep the volume/surroundings and possible Opus format-change
confirmations explicit. This removes a diagnostic workflow, not its historical
reports or the evidence recorded in WEB-011/012.

#### Acceptance Cases

- The device card exposes one tone action and no matrix controls or report UI.
- Matrix POST/report endpoints are no longer registered; no matrix code or
  progress states remain in the web application.
- Existing tone adjustment, confirmation, progress, Stop, keyboard/mobile and
  non-JavaScript behavior remain available.

### WEB-015: Talkback Response Category

The owner chose on 2026-12-10 to learn why Protect answers WebRTC talkback with
HTTP 500. Classify the talkback response body into one fixed category (`empty`,
`filter_addr_required`, `stream_id`, `error`, `json` or `other`) and show or log
only that category with the HTTP status. Wait at most 750 ms after negotiation
for the body; never delay or block audio beyond that.

#### Acceptance Cases

- A simulated 500 with a private error body reports category `error` and no body
  text, identifiers or addresses in progress, logs or UI.
- A late or missing body does not fail the test.

### WEB-016: Doorbell-Style Talkback Stream

Historical experiment superseded by WEB-021 for the horn test.

The owner chose on 2026-12-10 to align the WebRTC handshake with the doorbell
reference, as an experiment to find why the horn is silent. After the first
stream is negotiated, request a second livestream on channel 2 and use its
stream ID as the talkback `msId`; if it fails or times out (3 seconds), keep
using the first stream's ID. When the talkback response carries its own stream
ID, answer the follow-up media offer (bounded wait of 2 seconds) and bind the
same audio track to the matching transceiver in addition to the first stream.
An unrelated follow-up offer must not count as assigning the talkback track.
Log whether that track was assigned or the bounded wait expired, without IDs or
signaling contents. If the wait expires, retain the existing fallback to the
independently negotiated track.
Cleanup removes every distinct stream. Authentication failures still stop the
test. This is unverified against hardware.

#### Acceptance Cases

- A simulated doorbell-style peer receives talkback with the second stream's
  ID, audio on two tracks, and removal of all three stream IDs.
- An unrelated follow-up offer before the talkback offer does not prematurely
  end the wait. A missing matching offer is reported before the bounded fallback.
- Without a second stream or talkback stream ID, behavior matches WEB-015.

### WEB-017: Pulsed Test Tone

The owner requested on 2026-12-11 that the solid tone become a beep because it
is drowned out in the shop. The single tone pulses as 250 ms beeps with 250 ms
gaps and 10 ms ramps, keeping 440 Hz, the 900 ms leading silence, the 300 ms
tail and the whole-second duration setting. The packet count is unchanged.

#### Acceptance Cases

- Decoded audio shows beeps at the configured level and silence in each gap,
  the lead-in and the tail.

### WEB-018: Browser Playback of Generated Test Audio

Historical proposal superseded by WEB-019 before release. Its verification
below applies to the earlier replay implementation, not the live monitor.

The owner requested on 2026-12-11 a way to hear generated test audio on the
computer, including during a horn test, to investigate inaudible output.
The proposed monitor decodes the same pre-encoded Opus packets supplied to the
horn transport into a browser-playable WAV. An authenticated operator can
explicitly play, mute and adjust the computer output after generation, including
during setup or transmission and after the test. The most recent generated
preview is held in memory until the next test or server restart.

The monitor is an independent replay, not a synchronized live feed or proof
that any packet reached the horn; it can include packets never transmitted.
Do not autoplay. Keep the existing horn sound confirmations, Stop and
non-JavaScript test behavior. Preview errors must be visible and must not change
the horn test outcome. No console credentials, device IDs or remote responses
are included in the preview.

#### Acceptance Cases

- The WAV decodes the actual Opus packets passed to the transport, with the
  same duration, level, beeps and silence.
- The player appears after generation during an active test and remains usable
  after completion or failure, subject to the next test replacing the preview.
- Preview retrieval requires application authentication and rejects stale
  attempt numbers; decoding failures return an error rather than silent audio.
- Local playback starts only on user action and does not claim horn playback.

### WEB-019: Live Computer Audio Monitor

On 2026-12-11 the owner clarified that the computer should stream the audio
with only a mute/unmute control, rather than replay a generated file. Replace
the WEB-018 replay with a monitor of the same Opus packets after successful
local WebRTC writes. It is muted by default; the operator can unmute before or
during a test and mute again without affecting the horn. No prior sound is
replayed when joining late. Browser and network buffering may cause delay;
local monitoring is not proof of horn receipt or playback.

The monitor requires application authentication and an eligible selected horn.
Bound and isolate the monitor's queue so slow clients never block transmission;
report monitor failures visibly without changing the horn test outcome. Keep
existing confirmations and non-JavaScript horn tests.

#### Acceptance Cases

- A listener receives decoded samples from packets after successful local
  writes, but no unsent packets, even if the test fails.
- A muted-by-default control enables or silences computer audio without
  requiring a separate playback action or affecting the horn test.
- A slow or disconnected monitor does not stall the horn transmission.
- Late listeners receive only subsequent audio, and errors are visible.

### WEB-020: Recover Brief WebRTC Peer Disconnects

The owner provided Protect logs on 2026-12-14 showing a successful WebRTC
bootstrap, livestream and HTTP 200 talkback response, followed by transmission
stopping after the first packet with `WebRTC audio peer disconnected`. This
confirms a local WebRTC peer state change, not why it changed or whether the
horn received a packet.

Do not treat the transient `disconnected` peer state as immediately terminal.
Pause packet writes while waiting for reconnection, bounded by the remaining
WEB-013 scheduling-drift allowance and at most three seconds. Resume pacing
from the recovered connection without bursting packets. A failed or closed
peer, expired grace, cancellation or overall deadline still terminates the
test with a sanitized state-specific error. Keep local-send progress honest:
the written packet count does not prove remote receipt.

#### Acceptance Cases

- Simulated disconnect then reconnect resumes the send schedule within the
  allowed grace; no packet burst occurs.
- Failed/closed states and an expired grace stop with a useful sanitized error.
- Cancellation during the wait exits promptly and releases the test reservation.

### WEB-021: Native Horn Single-Stream Alignment

On 2026-12-14 the owner requested an implementation aligned with the native
horn capture. During that capture on Protect 7.4.114, one channel-1 livestream
was observed, followed by a talkback request using that stream ID and an HTTP
200 response containing the same ID. Recording began on an existing peer, so
earlier activity is unknown; audible playback during this capture was not
verified. An earlier Protect 7.3.74 capture also showed a single observed
livestream and the owner confirmed audible playback, despite HTTP 500 talkback.

Supersede WEB-016's second-livestream experiment: request only the channel-1
livestream and use its ID for talkback. If the response returns that same ID,
use the already negotiated audio track without waiting for another track.
If it returns a distinct ID, retain WEB-016's bounded follow-up offer handling
and fallback. Remove each distinct stream on cleanup. Keep WEB-012/013's
authentication, cancellation, status, safety and redaction rules, and WEB-019's
independent browser monitor. Local writes do not establish horn playback.

#### Acceptance Cases

- A simulated peer receives exactly one channel-1 livestream request and
  talkback using its ID, receives Opus, and observes stream cleanup.
- A same-ID HTTP 200 response does not trigger a duplicate track or the
  two-second distinct-track wait. HTTP 500 remains visible and permits the
  existing independently negotiated track; authentication errors stop sending.
- A distinct response stream retains bounded follow-up handling and cleanup;
  unrelated offers do not count as a matching track.

## Dependencies

Depends on REPO-004, REPO-007, and REPO-008 in [REPO](repo.md).
Depends on the private, firmware-dependent Protect API and operator network/TLS
configuration. Consumed by future zone/audio/SIP setup; those contracts do not
exist yet.
WEB-010 extends WEB-009; it does not change WEB-007's single-tone behavior.
WEB-011 supersedes WEB-010's active case selection; WEB-007 is unchanged.
WEB-012 records the retired matrix experiment. WEB-013 supersedes WEB-007's
single-tone transport details, preserving its safety and control requirements.
WEB-014 retires the matrix workflow and consumes WEB-013.

## Acceptance Cases

- Audio-format diagnostics require authentication, CSRF and a current eligible
  selection; GET, stale/forged selections and overlapping operations do not
  contact Protect. A replaced client cannot publish its result or sign-in state.
- An explicit diagnostic makes one authenticated descriptor GET without login
  refresh, token minting, settings writes, encoding or opening a stream.
- Descriptor results preserve a reported format different from the test encoder,
  distinguish missing fields and omit arbitrary response fields.
  Oversized, malformed, trailing or invalid documents produce explicit errors.
- Descriptor failures show received HTTP status without fallback data;
  401/403 requires explicit sign-in, and cancellation retains its identity.
  Full-page, enhanced, keyboard/mobile and error paths remain usable.
- An explicit audio test obtains fresh Protect authorization before dialing,
  uses the returned token consistently in the WebSocket query/header/cookie,
  and never follows authorization redirects or exposes token-bearing errors.
- Only token POST 404 after successful bootstrap selects cookie-only session
  authentication; fixtures require Origin, the exact speaker query and current
  TOKEN cookie with no token query, X-Token, REST CSRF or unrelated cookies.
  Cookie rotation is honored; an expired session cannot open a socket.
- Token-endpoint 404 after successful bootstrap uses the current session token
  once, with a visible/logged warning; it never replays after stream failure.
- Bootstrap 404 and refused/malformed/other failed token responses stop without
  dialing or falling back; Stop cancels preflight. Errors/logs distinguish stages.
- Cached diagnostics include the reported speaker mode (unknown when absent)
  without writing speaker settings or inferring that the horn is transmitting.
- Fresh startup without a bootstrap secret fails clearly.
- The bootstrap login cannot read or change Protect settings before replacement.
- Restart with the old environment value does not reset a changed password.
- An initialized Compose deployment can restart without the bootstrap value.
- Settings exceeding 64 KiB are rejected without changing disk or memory state.
- Missing/incorrect mutation tokens and cross-origin POSTs are rejected.
- Password replacement invalidates existing sessions; logout cannot reuse one.
- Saving a Protect password never returns it in HTML; changing host requires
  explicitly providing credentials.
- A simulated HTTPS console returns speakers, cameras, and chimes without any
  talkback requests; one expired session is refreshed, persistent refusal stops.
- Discovery accepts a valid document up to 4 MiB and rejects larger responses,
  including trailing data beyond the boundary.
- A login HTTP 499 presents an empty authenticator-code field without exposing
  the response body or credentials or retrying without operator input.
- A valid code completes sign-in; an invalid code is not echoed, the sixth
  code attempt within one minute is rejected, and codes do not change settings.
  Sign-in does not fetch inventory; a separate discovery follows it.
- Session expiry requests fresh verification without reusing a previously
  submitted code; pending verification survives a page refresh, not a restart.
- A verification form from before a connection save cannot send its code to the
  replacement console. Overlapping discoveries are rejected, and superseded
  clients cannot restore inventory or verification state after a save.
- A failed browser request leaves no submitted code in its input. Successful
  verification followed by an inventory error permits code-free inventory
  retries without exhausting the verification allowance.
- Untrusted console names render as text in full pages and htmx fragments.
- Core forms work without JavaScript and remain usable on narrow screens.
- Sign-in and verification make only login requests. Initial discovery without
  sign-in is rejected without contacting the console or submitting a code.
- The authenticator dialog focuses its input, supports keyboard cancellation,
  clears canceled/submitted codes in the enhanced UI and shows rejection/network
  errors inside it.
- False speaker or adoption flags are hidden by default; devices with
  unknown/true flags on both fields remain visible, even when disconnected.
  Show all restores hidden devices without another console request. Diagnostic
  output preserves unknown/false distinctions and never exposes raw secrets.
- Missing/blank names get visibly generated model/short-ID labels, not guessed
  upstream names. Authenticated downloads include all cached devices and omit
  names/IDs/addresses/credentials; empty reports use an array, not null.
- Copy failure shows a download alternative. Export does not contact the console,
  and saving connection settings invalidates the cached report.
- Audio test rejects stale forms, cameras, unknown/unadopted selections and
  missing confirmation without encoding or opening a stream.
- Audio test validates digital level and duration on the server and honors
  their selected values, including silence and the maximum duration.
- Encoded/decoded tone checks cover signal peak, frequency, fades and silence.
  TLS fixtures cover cookie/origin/destination, whole ADTS binary frames,
  bounded pacing, cancellation and refusal without audio replay.
- Actual frame-write progress is visible only to authenticated users; the
  selected horn shows approximate source phases, failure and stop states without
  asserting physical playback.
- Unexpected peer closes include a numeric close code when available and a
  sent-frame count, but never include the peer's arbitrary close reason.
- Overlap and saves are rejected during a test; Stop cancels encoding and releases
  the operation. Browser failure remains visible; ordinary POST controls remain
  available without JavaScript.
- Console search requires a replaced bootstrap password, authentication and CSRF.
- Matrix rejects unconfirmed, stale or ineligible requests and overlaps without
  opening audio. Its report contains two AAC cases followed by three separately
  acknowledged Opus/RTP cases and safe metadata/timings, never
  secrets or device identifiers. Failed cases preserve observed statuses; lost
  authentication skips the remainder without refresh. Stop during preparation
  prevents every audio case and releases the reservation. Download reads the
  cached report without any new Protect requests.
- Malformed/truncated UDP fields cannot cause a panic; duplicate IP replies do
  not create repeated candidates. Socket errors and overlapping searches are visible.
- Searching does not clear unsaved credentials in the enhanced form; selecting a
  candidate explicitly reloads the form and does not persist or authenticate it.

## Decisions

Owner decision recorded 2026-12-08: add a single-button eight-case AAC matrix
with one sanitized report to reduce manual back-and-forth. The owner selected
bitrate × preload × initial-wait comparisons, sequential execution, one horn,
one-second tones, the existing Stop control, a 50-second ceiling and termination
on lost authentication. This explicitly permits the delayed-start comparison
for WEB-009 only; WEB-007's immediate-start default remains unchanged.
No playback success, WebRTC signaling compatibility, guessed endpoint probes,
automatic retries or device-setting changes are approved or verified.

Owner decision: append one direct Opus/RTP tone experiment to the matrix after
the unchanged AAC cases, with separate acknowledgement of the possible
persistent talkback-format change. Do not attempt automatic restoration. This
approves a diagnostic experiment only; it does not establish audible playback,
general Opus speech support, WebRTC/DataChannel compatibility or format
restoration semantics.

Subsequent owner decision: reduce AAC tests to two and compare three distinct
direct Opus/RTP bitrates, while investigating actual WebRTC separately.
This changes the active matrix selection, not the historical WEB-009/010
decisions; WebRTC support and physical playback remain unverified.

Owner decision recorded 2026-12-09: add an actual WebRTC experiment to the
matrix for simple testing and copying results. This approves a bounded
diagnostic, not a claim of horn compatibility or audible playback.

Explicit owner choices: web UI from the start, not CLI-first; built-in single
administrator login; environment/.env bootstrap with forced first replacement.
Docker-first FFmpeg packaging was separately chosen for later audio work.
These supersede the earlier CLI-first/no-new-UI proposals.

Owner requirement recorded 2026-12-04: one instance must eventually integrate
multiple independent Protect consoles. Testing may initially use one console.
The current slice stores one connection; multi-console configuration, migration,
and management are not implemented. This requirement does not approve an
unsettled cross-console paging/failure policy.

Owner requested local-console detection on 2026-12-04 and chose API-key
feasibility investigation before a new account/MFA flow. A UniFi-hosted OAuth
flow and API-key-authorized live horn paging are not established capabilities.

Subsequent owner clarification on 2026-12-04 selected UniFi email/password
followed by an authenticator code. This supersedes local-account-only guidance;
it is not approval of a hosted OAuth button or federated IdP authorization.

Later on 2026-12-04 the owner requested verification during Protect login rather
than discovery, preferably as a popup. The owner selected an incremental filter:
hide explicit Speaker: No, retain unknowns, and inspect diagnostics before
refining identification. A model allowlist is a possible later paging policy,
not implemented here. Camera paging is not authorized in this scope; possible
future camera support is conditional on resolving cross-device audio sync.

Subsequent owner choice on 2026-12-04 adds explicit Adopted: No to the default
filter. Unknown adoption remains visible, and Show all restores unadopted entries.
This is inventory visibility, not playback eligibility. The owner prioritizes a
real single-horn audio test before Talk integration.

The owner requested a gentle test tone and selected runtime FFmpeg generation
over a fixed embedded asset on 2026-12-04. This authorizes an explicit hardware
test feature, not automatic sound or claims that full-volume playback is safe.
On 2026-12-07 the owner reported not hearing the test and requested adjustable
digital level from 0 to 100% and duration from 1 to 30 seconds to investigate.
This does not establish that loudness is the cause or that full level is safe.
Later on 2026-12-07 the owner chose live transmission progress plus approximate
tone timing, rather than a transmission-only indicator. This does not authorize
claims about actual sound reaching the horn.
Later on 2026-12-07 the owner requested alignment with researched horn clients.
The handshake uses explicit TOKEN/Origin and a separate streaming HTTP client
with a 15-second dial bound. This is compatibility alignment, not a confirmed
diagnosis of the zero-frame closure on Protect 7.3.74. Existing no-replay,
non-burst pacing and transport-only shutdown safeguards remain in place.

Later on 2026-12-07 the owner requested closing gaps found in VoIP to Horns.
After clarification, the owner chose fresh Protect-token authentication and
read-only cached speaker-mode diagnostics, with no mode changes. The owner
explicitly retained 24 kHz pending evidence supporting a format change.
Token acquisition/query/header behavior follows protocol observations in that
reference, not copied implementation; hardware compatibility is unverified.
This supersedes the earlier login-cookie-only handshake, not the no-replay,
TLS/redirect, pacing or shutdown safeguards.

Later on 2026-12-07 the owner reported an authorization HTTP 404 after updating
and requested clearer per-attempt diagnostics, delegating the next compatibility
step. The implementation choice is a visible session-token path only for token
POST 404 after successful bootstrap, matching the reference's optional-token
concept without its broad failure fallback. The prior mandatory-token behavior
blocked before dialing. Its generic error did not prove which endpoint failed;
the token endpoint is suspected, not hardware-verified. No mode or codec change
is authorized by this follow-up.

Subsequent operator logs confirm token POST 404, a successful WebSocket upgrade
and an empty close frame about 120 ms later, during the implementation's 400 ms
no-data wait. The operator reports cached speaker mode `talk`. The delegated
implementation choice is to remove that redundant idle wait and immediately
stream the existing 900 ms leading silence. An initial-data deadline is a
hypothesis, not a confirmed firmware requirement or a verified hardware fix.
Authentication, 24 kHz format, pacing and device settings are unchanged.

On 2026-12-08 the owner selected a separate read-only audio-format diagnostic
button using talk2horn's existing Protect sign-in, rather than further browser
automation. This authorizes the descriptor GET and allowlisted results/errors,
not audio, setting changes, implicit sign-in or an automatic codec change.
The documented private endpoint is a research lead from a Protect 7.1.x
reference; support on the operator's 7.3.74 console is not verified.

Later on 2026-12-08 the operator's descriptor returned HTTP 200 with AAC,
24 kHz, mono, serverudp, port 7004 and 16-bit sample depth. This confirms
reported NVR-facing metadata, not successful WebSocket authorization/decoding.
The owner requested a bounded initial-buffer experiment after comparing the
reference's approximately ten-frame preload with our steady startup pacing.
Implement it as an explicit off-by-default choice so the existing baseline
remains available. No codec, authentication, device-setting or extra-idle-delay
change is authorized by this experiment. Physical success remains unverified.

Subsequently on 2026-12-08, buffered attempts closed after about 29 and 61 ms
from arming, versus about 64 ms unbuffered. The owner requested the next bounded
handshake comparison: only the token-POST-404 path uses the current session TOKEN
as a cookie, without treating it as a minted token in the query/X-Token header.
This matches the cookie-only reference handshake documented for Protect 7.1.x.
Minted-token authentication, codec, pacing, optional preload and no-replay
behavior remain unchanged. The observed mismatch is verified; its causal role
and live playback compatibility are not.

Implementation defaults proposed for review, not independently owner-approved:
16-character minimum password; PBKDF2-HMAC-SHA256 with 600,000 iterations;
12-hour in-memory sessions (maximum 128); five login attempts per direct peer
per minute (maximum 1,024 tracked peers), two pending verification slots;
Secure cookies and verified outbound TLS by default, explicit development HTTP
and self-signed-console exceptions. Loopback-only native listen by default.
No recovery/email/registration/multi-user roles in this slice.

## Verification

WEB-021, 2026-12-14 on Windows amd64: `go test -race .\internal\protect
-run '^TestWebRTCToneNegotiatesAndSends$' -count=3`, `go test -race
.\internal\web -run '^(TestToneMonitor|TestSingleTone)' -count=1`, `go vet
./...`, `go build ./...`, `mingw32-make check-assets check-contracts`, and
`mingw32-make docs` with the existing Hugo 0.169.0 on PATH passed. The
simulated peer received audio; physical horn playback remains unverified.

`$env:GOFLAGS='-p=1'; mingw32-make check` was stopped after its Go stage
reported a cancellation-test failure; an earlier run also reported a
follow-up test scheduling-drift failure. The cancellation test passed in a
focused rerun, as did the shortened follow-up fixture. Separately,
`mingw32-make test-js test-e2e check-assets check-contracts` passed the 14
unit and 6 HTTP tests but stopped at the browser suite: 52 passed, 3 skipped,
and Chromium's Web Audio analyser assertion failed. `npm run test:smoke --
--grep 'computer monitor plays streamed PCM' --repeat-each=3` failed the same
assertion in all three repetitions. On the unchanged main baseline,
`npm run test:smoke -- --grep 'computer monitor plays streamed PCM' --workers=1`
passed; on this change, `npm run test:smoke -- --grep 'computer monitor plays
streamed PCM' --repeat-each=3 --workers=1` passed all three repetitions. These
checks do not verify audible PC or horn playback.

WEB-020, 2026-12-14 on Windows amd64: `go test -race ./internal/protect
-run '^TestWebRTCPeerReconnectWait$' -count=5`,
`go test ./internal/protect -run '^TestWebRTCToneNegotiatesAndSends$' -skip
ThirtySeconds -count=1`, `npm run test:smoke -- --grep 'computer monitor plays
streamed PCM' --repeat-each=3`, `GOFLAGS=-p=1 mingw32-make check`, and
`mingw32-make docs` passed. The full check initially failed the Chromium
Web Audio analyser assertion; the focused test passed three repeats and the
subsequent full check passed. Peer recovery was validated with simulated states
in the reconnect helper; normal transmission was exercised with a simulated
WebRTC peer. The resumed send schedule and reservation release after a
disconnect were not tested end-to-end. The operator's logs establish a local
peer disconnect after HTTP 200, but do not establish its cause or prove horn
receipt or playback.

WEB-016 and WEB-020, 2026-12-14: the operator reported HTTP 200 talkback
followed by a local peer state of `closed` during sending. Cleanup reported
zero packets even though transmission had started. A simulated remote peer
closure reproduced both the closed-state error and the lost count; cleanup now
retains the successful local-write count. An unrelated follow-up offer could
also incorrectly end the wait for the matching talkback track. A simulated peer
reproduced that missing-track behavior; the corrected path waits for the match
or the existing deadline. Neither simulation establishes why the physical
console closed its transport or proves horn receipt or playback. On Windows
amd64, `go test -race ./internal/protect -run
'^TestWebRTCToneNegotiatesAndSends/(doorbell_unrelated_followup|doorbell_missing_followup|peer_closes)$'
-count=5`, the focused Protect and web tests, `npm run contracts:check`, and
`mingw32-make docs` passed. `GOFLAGS=-p=1 mingw32-make check` passed its Go,
build, unit and JS stages but failed the existing Chromium Web Audio analyser
test; its error snapshot reported that the monitor fell behind. Isolated
repeats included both passes and failures; a subsequent full `GOFLAGS=-p=1
mingw32-make check` passed. Hardware playback remains unverified.

WEB-019, 2026-12-11 on Windows amd64: `GOFLAGS=-p=1 mingw32-make check`,
`go test -race ./internal/web -run
'TestToneMonitor|TestBootstrapAndRestart|TestSingleTone' -count=1`,
`npm run test:e2e -- --grep 'tone test requires confirmation'`,
`npm run test:smoke -- --grep 'computer monitor plays streamed PCM'`, and
`mingw32-make docs` passed. The server test compares decoded samples from
locally sent packets, including a late listener and an early transport failure.
The Chromium test exercises a real Web Audio graph with simulated PCM, including
mute; the equivalent real graph was not tested in Firefox, WebKit or mobile.
No audible PC output or horn playback was verified.

WEB-018, 2026-12-11 on Windows amd64: `GOFLAGS=-p=1 mingw32-make check`,
`go test -race ./internal/audio ./internal/web -run
'TestOpusPreview|TestTonePreview|TestToneCard|TestSingleTone|TestBootstrapAndRestart'
-count=1`, `npm run test:e2e -- --grep 'tone test requires confirmation'`,
`mingw32-make docs`, and `npm run contracts:check` passed. The browser test
plays a muted WAV fixture in Chromium and Firefox; the Windows Playwright WebKit
build reported unsupported playback and exercised the error message instead.
Neither audible PC output nor horn playback was verified.

WEB-016, 2026-12-10 on Windows amd64: `GOFLAGS=-p=1 make check` passed and
`go test -race ./internal/protect -run TestWebRTCTone -skip ThirtySeconds
-count=3` passed against a simulated doorbell-style peer. Horn behavior is
unverified.

WEB-015, 2026-12-10 on Windows amd64: `go test -race .\internal\protect -run
WebRTC -skip ThirtySeconds -count=2` passed, and the 30-second test passed in
isolation; it failed with a scheduling hitch when run alongside the other tests.
Horn behavior is unverified.

The operator's 2026-12-10 version-8 report showed all 110 WebRTC packets
written locally at 20-21 ms intervals despite talkback HTTP 500. The operator
could not listen; horn receipt and audible playback remain unverified.

WEB-013, 2026-12-10 on Windows amd64: `GOFLAGS=-p=1 make check` passed,
including race-enabled Go tests, browser tests and a 30-second Opus/WebRTC
test against a simulated peer, before additional guard-only tests were added.
The added tests passed with `go test -race .\internal\web -run
'^TestSingleTone' -count=1`. The long test sent 1,560 packets; hardware
playback and native Linux operation are not established by these checks.

WEB-012, 2026-12-09 on Windows amd64: `go test -race .\internal\protect
-run TestWebRTC -count=5` passed with a simulated peer receiving Opus and
stream removal; `make check`, `make check-security`, and `make docs` passed.
An earlier concurrent `make check` run failed the existing audio scheduling
drift test; the isolated rerun passed. Local container validation was blocked
by an unavailable Docker engine. Actual AI Horn WebRTC playback is unverified.

The operator's later version-5 report showed that the SDP answer was applied,
but adding the first ICE candidate failed before the placeholder channel
opened. It did not disclose the candidate or establish why it was rejected.
On Windows amd64, `go test -race .\internal\protect -run TestWebRTC -count=3`
passed for malformed candidates, candidate limits and a simulated media peer.
`make check` passed before the final test-only additions; the updated focused
Go tests and `make docs` passed afterward. Horn playback remains unverified.

The operator's version-6 report showed five rejected `sdp_attribute`
candidates, each categorized as a foundation parse error, followed by a
bootstrap deadline. No WebRTC audio was sent; physical playback remains
unverified. On Windows amd64, `go test -race .\internal\protect -run
TestWebRTC -count=3`, `make check`, and `make docs` passed after normalizing
the SDP attribute prefix. A simulated peer received Opus using trickled
SDP-attribute candidates absent from its answer.

The operator's subsequent version-6 report reached the open placeholder
channel and a livestream HTTP 200, but failed at `webrtc_offer` before sending
audio. The report does not identify which offer step failed. A local
inspection of the earlier native capture found the active audio track used
`audio-stream.` followed by the returned livestream ID; the previous exact-ID
comparison did not accept that form. This corrects the earlier assessment that
the native IDs matched exactly. The report does not prove that this mismatch
caused the operator's latest failure; physical playback remains unverified.
After the compatibility change, on Windows amd64 `make check`, `make docs`
and `go test -race .\internal\protect -run TestWebRTC -count=3` passed; the
simulated peer received Opus with the prefixed ID and rejected an unrelated
track with a sanitized category. An initial targeted matrix race test failed
on RTP scheduling; an isolated rerun and the full check passed.

The operator's version-7 report reached the open bootstrap channel and
livestream HTTP 200 but failed at `webrtc_channels`; no WebRTC audio was sent.
The report does not establish which channel event or negotiation milestone
caused the failure. The earlier native capture included an unframed API error,
but it does not prove that the same message caused this failure.
On Windows amd64, `go test -race .\internal\protect -run TestWebRTC -count=3`
and the focused matrix report tests passed with simulated channel errors.
`make check` failed twice on timing-sensitive audio tests; those tests passed
in isolation, and `make check` passed with `GOFLAGS=-p=1` to serialize Go
packages. `make docs` passed. Horn playback remains unverified.
The final milestone-field rename was followed by focused WebRTC and matrix
report race tests.

The operator's version-8 report showed an invalid framed API message after the
answer and talkback request were queued. No WebRTC audio was sent. In the
earlier native capture, a talkback response header and body-frame header arrived
in one data-channel message, with the declared body in the next message.
The prior decoder rejected that split. This is a plausible explanation for the
report, not proof that the operator's message was identical.
On Windows amd64, `GOFLAGS=-p=1 make check` passed before the final
header-validation refactor; afterward `go test -race .\internal\protect -run
TestWebRTC -count=3` and `make docs` passed. A simulated split talkback 500
reached Opus transmission; split 401/403 responses stopped without audio.
With `GOARCH=386 CGO_ENABLED=0`, `go test .\internal\protect -run
TestWebRTCFrameDecoderBoundsAndCallback -count=1` also passed on Windows.
Physical horn playback remains unverified.

Executed 2026-12-02 on Windows amd64: `make check`, `make check-workflows`,
`make check-security`, and `make docs` passed. Desktop/mobile browser inspection
and post-restart password verification were also performed. Detailed scope,
toolchain differences, and limitations are in [verification](../verification.md).
Container checks were attempted but blocked by the unavailable Docker engine.
Tests, browser checks, container checks, and hardware observations are separate
evidence. Windows filesystem replacement
must not be described as a universal atomic/crash-durable guarantee.
No real console, credentials, SIP registration, or physical audio has been tested.
- Startup preload is off by default and requires an explicit per-test checkbox;
  invalid values fail before encoding or dialing. The selected choice survives
  stopped/failed results, works with native forms/htmx and is identified in logs.
- The preload sends ten ordered complete messages inside a 100 ms fixture
  startup deadline, then maintains normal paced gaps without catch-up bursts.
  Short streams do not duplicate frames; cancellation interrupts preload, and
  closure allows the queued audio duration plus the existing final drain.
