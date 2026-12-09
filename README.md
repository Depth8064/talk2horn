# talk2horn

Planned UniFi Talk-to-Protect AI Horn paging bridge: a single Go daemon that
receives SIP paging calls and streams audio to configured horn zones.
The selected audio backend is a separately packaged FFmpeg executable, with
Docker-first deployment; no custom or pure-Go AAC encoder is planned for v1.

**Status: authenticated web setup, Protect discovery and an explicit horn test tone.** Sign in,
replace the bootstrap password, save a Protect connection, and discover its
speakers, cameras, and chimes. SIP registration, live audio, zones, and
paging are not implemented. See the
[investigation and implementation plan](docs/implementation-plan.md) for
corrections to the initial handoff, recommendations, milestones, and open decisions.

Use **Find local consoles** to look for candidate addresses from the server's
network without sending credentials. Docker bridges and VLANs may hide devices;
manual entry remains available. This version saves one connection and uses
console-account authentication. Multi-console management and API-key pairing
are not implemented yet.
UniFi password accounts can complete six-digit authenticator challenges in the
web UI where the console permits this login method. Codes are never saved;
expired sessions or restarts may require fresh verification. Federated SSO and
push/passkey authentication are not implemented.
Use **Save and sign in** to complete verification in a popup (an ordinary form
without JavaScript), then discover inventory separately. Devices explicitly
reporting **Speaker: No** or **Adopted: No** are hidden by default; **Show all devices** restores
them for inspection. Expand device diagnostics for safe model/firmware and
reported capability metadata. Unknown capability remains visible. This is not
a paging allowlist, and camera paging remains out of scope.
Unnamed devices get clearly marked model/short-ID labels. Copy or download
sanitized diagnostics from the cached inventory to investigate firmware and
capability differences without exporting names, IDs, addresses or credentials.

Adopted AI Horn Speakers offer a confirmed **Play test tone** and
**Stop test tone**. Set digital peak level from 0% to 100% and duration from
1 to 30 seconds; defaults are 1% and one second. Physical loudness depends on
the device, and 100% may be loud. Lower its Protect volume, check the area and
start low. The test does not change saved volume
or alarms. A transmitted tone is not proof of audible playback.
The horn card shows sent-frame progress and an approximate tone/silence indicator;
it cannot confirm actual horn playback.
Docker includes FFmpeg; native audio tests require it on PATH.
`go run ./cmd/server -check-audio` checks encoding locally without emitting sound.

This repository starts from
[`mstrhakr/go-template`](https://github.com/mstrhakr/go-template/tree/f281859b8c912ab7e251c7b2a6ddcaf6e663393b)
at `f281859b8c912ab7e251c7b2a6ddcaf6e663393b`, retaining its license and working
web-service baseline. Historical template verification is not application or
hardware verification. The [web contract](docs/contracts/web.md) separates
owner choices, implementation defaults, and verification.

## Foundation

A small Go web application: one executable, Go with maintained YAML support,
escaped HTML templates, local htmx, and small browser JS modules. Node is used
for development/testing only; no Node production server or frontend bundler.

## Start here

Install Go **1.27.5** (see `go.mod`), then:

```sh
# Bash: choose a unique bootstrap password (at least 16 characters).
read -rs -p "Initial admin password: " APP_ADMIN_PASSWORD; export APP_ADMIN_PASSWORD
APP_COOKIE_SECURE=false go run ./cmd/server
curl http://localhost:8080/healthz
```

Open <http://localhost:8080/>, sign in as `admin`, and replace the initial password.
`APP_COOKIE_SECURE=false` is for local HTTP only; leave it true behind HTTPS.
On PowerShell, set `$env:APP_ADMIN_PASSWORD` and `$env:APP_COOKIE_SECURE` before
running `go run .\cmd\server`.
Set `APP_ADDR=127.0.0.1:9000` to change the listener and `APP_LOG_LEVEL=debug`
to adjust JSON logging. The native default is loopback-only.
The service validates configuration and shuts down gracefully on SIGINT/SIGTERM.

## Develop

Install Node **24**, GNU Make, and a C compiler for Go's race detector. Then:

```sh
make setup      # locked npm install, browser binaries (once)
make test       # ALL Go, JS/unit, API, and browser tests
make check      # tests + vet/format/build + contracts + embedded assets
make build      # bin/server
```

On Linux, Playwright may also need system libraries:

```sh
npm exec -- playwright install --with-deps chromium firefox webkit
```

Use `make` for a command list; VS Code's default Test task runs `make test`.
Focused targets: `make test-go`, `make test-js`, `make test-e2e`.
A separate test.sh is unnecessary: Make owns the orchestration. `make check`
does not silently include Docker, Hugo, or vulnerability scans; run their explicit
checks when those surfaces change, as described in the development guide.

Make is optional; see the Makefile for equivalent Go commands.

```text
cmd/server/       process wiring, lifecycle, health probe
internal/config/  validated environment configuration and durable YAML settings
internal/auth/    password hashing, bounded sessions and login rate limits
internal/protect/ authenticated console discovery and bounded horn talkback
internal/audio/   adjustable test-tone FFmpeg encoding and strict ADTS validation
internal/web/     HTTP handlers, HTML layouts/partials, embedded assets
tests/            JS/unit, API, desktop/mobile browser regressions
scripts/          test, security, CI/release and repository setup helpers
docs/contracts/   canonical behavior definitions (not published by default)
docs/             self-contained Hugo documentation site
.github/          CI, dependency updates, opt-in publishing
```

Keep application logic in focused `internal` packages as requirements emerge.
No database, scheduler, or client-rendering framework is required.
Go owns business rules and escaped HTML; htmx owns server-driven updates; small
JS modules own browser-local behavior. Setup forms also work with JS disabled.
See the [contract guide](docs/contracts/README.md).
The structure draws on network-list-sync, audplexus, and PrintMaster patterns;
no application code was copied.

## Deploy locally

```sh
cp .env.example .env
# Edit .env: set APP_ADMIN_PASSWORD to a unique 16+ character password.
docker compose up --build -d
docker compose logs -f
docker compose down
```

Compose binds `127.0.0.1:8080` by default. Change `APP_PORT` in `.env` for its
host port; native Go execution reads exported variables, not `.env`.
The image is multistage, non-root, and includes a built-in health probe. Compose
uses a read-only filesystem and drops Linux capabilities. Put a TLS reverse
proxy in front of any remotely accessible deployment and set
`APP_COOKIE_SECURE=true`. The named data volume retains the changed password
hash and Protect credentials across restarts. Removing it resets setup.

Protect certificate verification is enabled by default; self-signed consoles
require an explicitly warned exception in the UI or a trusted certificate.
Protect credentials are stored in plaintext in the private data volume, not in
browser storage. Restrict its access and backups. Never share a data directory
between running instances.

## Documentation

Install Hugo **0.169.0** from its [official releases](https://github.com/gohugoio/hugo/releases),
verifying the release checksum, then:

```sh
make docs-serve  # http://localhost:1313/
make docs       # docs/public/
```

Start with [getting started](docs/content/getting-started.html),
[architecture](docs/content/architecture.html),
[development](docs/content/development.html), and
[deployment](docs/content/deployment.html). Content, layouts, and styles live
together under `docs/`, with no third-party theme.

## Automation and privacy

- CI runs change-scoped checks with a stable required `CI gate`; PR validation
  is read-only and secret-free. Contract-only changes skip app jobs.
- Dependabot groups minor/patch updates per Go, npm, Docker, or Actions ecosystem;
  majors get individual PRs. Version checks are weekly; security updates are
  separate. Some tool pins and vendored htmx assets need manual maintenance.
- Actions/base images/tools are pinned; npm installs skip lifecycle scripts.
- **Publishing is opt-in.** After setup, `PUBLISH_CONTAINER=true` enables dev
  images from relevant passing main CI. Beta/RC are explicit actions; normal
  releases use Release Please PRs, full validation and environment approval.
- Initial downloads: Linux/Windows x64, macOS x64/ARM64. Images: Linux x64.
- Downloads include checksums/provenance; image tags separate dev/beta/RC/normal.
- Pages requires `PUBLISH_DOCS=true`, Pages configured for GitHub Actions, and
  a manual default-branch run with explicit publication confirmation.
- **A private repository can still have a public Pages site.** Review content
  and access controls before enabling publishing. Repository/package visibility
  is never changed by these workflows.

See [delivery and setup](docs/content/deployment.html) and
[security policy](SECURITY.md). GitHub settings do not automatically transfer
to repositories created from a template.

## Use as a template

Create your new repository, change the module path with `go mod edit
-module=github.com/OWNER/PROJECT`, update imports under `cmd/server/`, and
rename template/docs/release project titles. Review the license, contracts,
repository settings, and publishing opt-ins before sharing. Preview setup:

```sh
node scripts/setup-github.mjs --repo OWNER/PROJECT
```

The public-repo baseline requires explicit `--apply`; add `--enable-publishing`
only when ready to authorize publication. It never changes visibility.
Run `make check`, `make docs`, and the Compose deployment before adding features.
