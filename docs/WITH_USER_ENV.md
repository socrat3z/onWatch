# with-user-env Image

The optional container image for **Antigravity** (`agy`), whose quota data needs
an interactive OAuth login and a local CLI, plus credential volumes for several
**Codex** and **Claude** accounts. Codex and Claude need no CLI in the image:
onWatch reads their credential files directly.

This is a fork-only addition. The stock `Dockerfile` and `docker-compose.yml` are
untouched, so the default build is still upstream's distroless image.

## Multiple accounts

> The provider-neutral model - discovery, aliases, health, API, metrics, and the
> host (non-container) setup - is documented in
> [Multiple Accounts Per Provider](MULTI_ACCOUNT.md). This section covers the
> container login path only.

Each provider uses a root with one safe, stable credential folder per account.
Choose a lowercase local name such as `work` or `personal`. For Antigravity, pass
it to the one-shot login command:

```bash
docker compose --profile login run --rm -e ONWATCH_LOGIN_ACCOUNT=work agy-login
```

For Codex and Claude, copy a credential file in as described under
[Authenticating](#authenticating).

Omit `ONWATCH_LOGIN_ACCOUNT` for `default`. Names allow lowercase letters,
numbers, `_`, and `-`, up to 32 characters. The dashboard discovers accounts,
offers a clear account picker, and lets users save a human-friendly display
alias without renaming the credential folder. Removing a folder stops polling
but retains its historical usage as a deleted account.

Existing single-account volumes are copied to `default` once, on first start, and
the original files are retained as a recovery copy. SQLite data is migrated
automatically; no manual database step is required.

### What happens to history recorded before account discovery

Everything polled before account discovery was enabled stays attached to a
reserved account named `default`, and nothing is ever reassigned to a named
account automatically - a merge would have to rewrite reset cycles, and there is
no reversible action for that yet. Concretely:

- The picker shows `default` labelled **Before account split**, with an
  explanation under the header. That row is the pre-discovery history.
- If the entrypoint copied your old credentials to a `default` folder (the
  normal upgrade path), `default` also keeps polling as a live account and the
  history is simply continuous.
- If no `default` credential folder exists, `default` stops gaining data but
  keeps all of it. Account reconciliation never soft-deletes a `default` that
  has data (an empty one is retired once a named login exists), because
  it is not backed by a credential directory like every other account.
- Removing a named account's folder soft-deletes that account. This now applies
  to an account that never started - one registered with missing credentials -
  which previously could not be removed at all. History is retained; Prometheus
  stops exporting series for it (see [Metrics](#metrics-and-deleted-accounts)).

### Account health

Each reconcile records whether the credential file a provider needs is present
and parseable. `GET /api/accounts` returns it per account, and the picker marks
an account that cannot poll along with the exact path onWatch looked at, instead
of showing an empty dashboard with no explanation. Antigravity accounts report
`unverified`: confirming that login needs the keyring, which discovery
deliberately never reads.

### Metrics and deleted accounts

Prometheus exports only live accounts. A soft-deleted account never gains new
data, so keeping its series would pin a frozen value and grow label cardinality
forever. Its history stays queryable in the dashboard and API.

### Configuration that is overridden in multi-account mode

One setting is deliberately ignored once account discovery is on. It emits one
startup `WARN` naming the setting and the reason:

| Setting | Ignored when | Why |
|---------|--------------|-----|
| `ANTIGRAVITY_SOURCE` | `ANTIGRAVITY_AUTH_ROOT` is set | The IDE probe cannot be scoped to one account home, so every named account polls through the `agy` CLI. |

### Codex alias collisions

Codex has two account sources: legacy onWatch profiles and native `auth.json`
homes under `CODEX_AUTH_ROOT`. Native accounts load after legacy profiles, so if
both use the same alias the legacy profile wins and the native account never
polls. That case now logs one `WARN` naming the alias and the winner. Rename one
of the two so the aliases differ.

> **Everything about this image lives in this document.** The provider setup guides
> ([Antigravity](ANTIGRAVITY_SETUP.md), [Codex](CODEX_SETUP.md)) cover host installs
> and provider configuration and link back here for the container path.

---

## Contents

- [Multiple accounts](#multiple-accounts)
  - [What happens to history recorded before account discovery](#what-happens-to-history-recorded-before-account-discovery)
  - [Account health](#account-health)
  - [Metrics and deleted accounts](#metrics-and-deleted-accounts)
  - [Configuration that is overridden in multi-account mode](#configuration-that-is-overridden-in-multi-account-mode)
  - [Codex alias collisions](#codex-alias-collisions)
- [Why this image exists](#why-this-image-exists)
- [Files](#files)
- [Quick start](#quick-start)
- [Authenticating](#authenticating)
  - [Codex](#codex)
  - [Anthropic](#anthropic)
  - [Antigravity](#antigravity)
  - [Checking and clearing a login](#checking-and-clearing-a-login)
- [The trust boundary](#the-trust-boundary)
  - [Daemon container vs login containers](#daemon-container-vs-login-containers)
  - [The command allowlist](#the-command-allowlist)
  - [Build-time supply chain](#build-time-supply-chain)
  - [Privilege drop](#privilege-drop)
- [Volume reference](#volume-reference)
- [Updating the pinned CLI](#updating-the-pinned-cli)
- [Testing](#testing)
- [Measured resource budget](#measured-resource-budget)
- [Troubleshooting](#troubleshooting)
- [Known limitations](#known-limitations)

---

## Why this image exists

Most onWatch providers authenticate with an API key from `.env`. Antigravity does
not: its quota comes from the `agy` language server, after an interactive browser
login, and the default distroless image has no shell and no CLI. This image
bundles `agy` so both the login and the polling happen inside the container.

Codex and Claude quota only needs the OAuth token file their CLI writes on any
machine, so the image ships neither CLI.

For each Antigravity account, the daemon spawns `agy` as a subprocess and keeps it
warm for five minutes (`agyDefaultWarmTTL`, `internal/api/antigravity_cli.go`).
That drives the memory budget below.

---

## Files

| File | Purpose |
|------|---------|
| `Dockerfile.with-user-env` | Debian-based runtime with the `agy` CLI, D-Bus, and gnome-keyring |
| `docker-compose.override-with-user-env.yml` | One volume per credential store, plus the isolated one-shot `agy-login` service |
| `docker-entrypoint-with-user-env.sh` | Allowlists the login command, starts D-Bus and the keyring, then drops to the `nonroot` user |
| `scripts/test-entrypoint-dispatch.sh` | Allowlist contract tests (no Docker required) |
| `scripts/test-with-user-env-image.sh` | Image smoke checks: bundled binary, absent CLIs, UID drop, volume writability |
| `.github/workflows/with-user-env.yml` | Runs both scripts on native `linux/amd64` and `linux/arm64` runners |

The image has these build stages:

| Stage | Base | Role |
|-------|------|------|
| `modules`, `frontend` | `golang:1.25-alpine` | Download Go modules and bundle the dashboard JS (same as the stock Dockerfile) |
| `builder` | `golang:1.25-alpine` | Compiles the static onWatch binary (shared with the stock Dockerfile) |
| `runtime` | `debian:bookworm-slim` | Final image. Debian rather than distroless because `agy` is a glibc binary needing a Secret Service |

---

## Quick start

Layer both Compose files explicitly - Compose only auto-loads the exact name
`docker-compose.override.yml`, which this deliberately is not:

```bash
docker compose -f docker-compose.yml -f docker-compose.override-with-user-env.yml up -d
```

Or set it once in your `.env` so plain `docker compose` commands pick it up:

```
COMPOSE_FILE=docker-compose.yml:docker-compose.override-with-user-env.yml
```

Without either, plain `docker compose up -d` builds the stock upstream image and
the login command below fails with `no such service: agy-login`.

---

## Authenticating

Antigravity logs in through its one-shot service. Codex and Claude take a
credential file or token that you already have.

```bash
docker compose build onwatch
docker compose --profile login run --rm agy-login     # Antigravity
```

### Codex

Copy the `auth.json` that `codex login` wrote on any machine into its own account
folder, then restart (which also fixes the file's ownership):

```bash
docker compose up -d
docker compose exec -u nonroot onwatch mkdir -p /auth/codex/work
docker compose cp ~/.codex/auth.json onwatch:/auth/codex/work/auth.json
docker compose restart onwatch
```

Repeat with another folder name for each account. Saved onWatch profiles in
`/data/codex-profiles/` work too - see
[Multi-Account Support](CODEX_SETUP.md#multi-account-support-v21112). OAuth
refresh tokens rotate, so give onWatch a login that nothing else refreshes.

### Anthropic

Claude accounts are stock onWatch; see
[Multiple Anthropic Accounts](ANTHROPIC_ACCOUNTS.md). In this image, use either:

- `ANTHROPIC_TOKEN`, or `ANTHROPIC_TOKEN_<NAME>` with an optional
  `ANTHROPIC_REFRESH_TOKEN_<NAME>`, in `.env`
- a copy of Claude Code's `.credentials.json` at
  `./onwatch-data/anthropic-profiles/<name>.json`, then restart

A default login made with `claude-login` on an earlier version of this image is
still read from the `claude-auth` volume: the entrypoint links the daemon's
`$HOME/.claude` to `/auth/claude/default/.claude` when that folder exists, and the
daemon refreshes it itself. A login made under another name was never polled; copy
it into the profiles folder:

```bash
docker compose exec -u nonroot onwatch sh -c 'mkdir -p /data/anthropic-profiles && cp /auth/claude/work/.claude/.credentials.json /data/anthropic-profiles/work.json'
docker compose restart onwatch
```

The image has no `claude` CLI, so upstream's five-hour auto-starter does not run
here.

### Antigravity

Runs bare `agy`. Antigravity has **no login subcommand** - it authenticates on
first run. Copy the printed authorization URL into a browser, sign in, paste the
returned code back into the terminal, then exit the CLI.

`agy` stores its OAuth session in the Linux Secret Service, or in a file under
the account's home when it decides the keyring is unavailable. The profile and
the login container's keyring both live in the account's folder in the
`antigravity-auth` volume. The daemon runs one keyring of its own, outside that
folder, so do not assume it can read a session that `agy-login` saved in a
keyring. See [which storage an account uses](#troubleshooting).

No `.env` setting is needed: the image sets `ANTIGRAVITY_AUTH_ROOT`, which enables
the provider and polls every account through `agy`.

To log out, use the in-TUI `/logout` command, or delete the account's folder from
the `antigravity-auth` volume.

### Checking and clearing a login

The dashboard and `GET /api/accounts` report account health. To log out, delete
the account's folder in its volume (or the profile file), or use `agy`'s in-TUI
`/logout`.

---

## The trust boundary

Be precise about this. The two container roles differ, and conflating them
overstates the isolation.

### Daemon container vs login containers

| | `onwatch` daemon | `agy-login` container |
|---|---|---|
| `./onwatch-data:/data` host bind mount | **yes** (inherited from `docker-compose.yml`) | no |
| `env_file: .env` - every provider secret | **yes** | no |
| Published port 9211 | **yes** | no |
| Credential volumes | all | Antigravity only |

The login service is declared **from scratch** in the override rather than
derived from the `onwatch` service, which is what keeps it clean. It cannot read
your Codex or Claude tokens, your `.env`, or `onwatch.db`.

Verify this yourself after any Compose edit - do not take it on faith:

```bash
docker compose -f docker-compose.yml -f docker-compose.override-with-user-env.yml \
  --profile login config
```

Confirm that `/data`, `ports:`, and your `.env` keys appear only under the
`onwatch` service.

### The command allowlist

The entrypoint accepts exactly one CLI command, bare `agy`. Anything else starting
with `agy` (`agy install`, `agy plugin list`, `agy --help`) exits **64** without
running: it is a full agentic CLI, and unrestricted in the daemon container it
would inherit every value in `.env` and the writable `/data` mount. Every other
argument goes to onWatch.

The check runs before any privileged work, which is what makes it testable without
Docker. `scripts/test-entrypoint-dispatch.sh` pins the contract in both
directions. Changing the allowlist means changing that test in the same commit.

### Build-time supply chain

`agy` is downloaded by exact release and its archive is checked against a SHA-512
pin for each architecture. No package manager beyond `apt`, and no install script,
runs at build time.

### Privilege drop

Root runs briefly at container start to fix ownership of freshly created named
volumes (Docker creates them root-owned), then `gosu` drops to UID 65532 for the
actual process. `exec` is used throughout, so PID 1 ends up being the real process
and signals propagate correctly.

`agy` is installed root-owned in `/usr/local/bin`, outside every writable volume,
and its auto-update is disabled.

---

## Volume reference

One volume per credential store. No source tree, project directory, or host path is
mounted into the login container. Deleting one volume logs out that provider only. On an install
upgraded from the single-account layout, delete the two legacy Antigravity volumes
as well, or their login is copied back.

| Volume | Mounted at | Written by | Contents |
|---|---|---|---|
| `antigravity-auth` | `/auth/antigravity` | `agy` + gnome-keyring | Per-account profile and encrypted OAuth session |
| `codex-auth` | `/auth/codex` | you, then onWatch | `<alias>/auth.json` |
| `claude-auth` | `/auth/claude` | earlier images, then onWatch | `default/.claude/.credentials.json` |
| `antigravity-profile`, `antigravity-keyring` | `/legacy/...` | earlier images | Copied to `default` once if they hold a login; empty on a new install |

---

## Updating the pinned CLI

Antigravity is pinned by version and **SHA-512** in `Dockerfile.with-user-env`.
Change the version, release ID, and both architecture checksums together.

1. Antigravity publishes the values in its platform manifests:

   ```bash
   curl -s https://antigravity-cli-auto-updater-974169037036.us-central1.run.app/manifests/linux_amd64.json
   curl -s https://antigravity-cli-auto-updater-974169037036.us-central1.run.app/manifests/linux_arm64.json
   ```

2. Update `AGY_VERSION`, `AGY_RELEASE_ID`, and the two `AGY_SHA512_*` values.
3. Build both architectures: `./scripts/test-with-user-env-image.sh --all-arch`.
4. Check the release notes for changes to authentication or credential paths, and
   that the language server still serves a readiness probe RPC
   (`antigravityProbeRoutes` in `internal/api/antigravity_client.go`). The smoke
   test has no credentials, so it cannot catch that.
5. Re-measure image size and memory, and update
   [Measured resource budget](#measured-resource-budget).

---

## Testing

Two scripts, kept out of the Go suite because they validate Docker packaging,
process ownership, and Compose inheritance rather than Go behaviour.

```bash
./scripts/test-entrypoint-dispatch.sh          # no Docker needed, ~1s
./scripts/test-with-user-env-image.sh          # builds and exercises the image
./scripts/test-with-user-env-image.sh --all-arch   # + cross build for the other arch
```

`test-entrypoint-dispatch.sh` checks that bare `agy` dispatches, that other `agy`
invocations and malformed account names are rejected with exit 64, and that other
arguments (including `onwatch codex profile save`) reach the daemon.

`test-with-user-env-image.sh` covers: `agy` reports its version, no Codex, Claude,
Bun, Node or npm binary is present, PID 1 runs as UID 65532, `agy install` is
refused, a fresh install gets no Antigravity account, and the credential
directories are writable by UID 65532. The `--all-arch` cross build is build-only
and needs emulation for the other architecture.

Both run in CI (`.github/workflows/with-user-env.yml`) on pushes to `main` and
`fork-overlay` and on pull requests, natively on `linux/amd64` and `linux/arm64`.

---

## Measured resource budget

Image size measured **2026-12-23** and binary size **2026-11-22**, `linux/amd64`,
Docker Desktop, with agy 1.5.14. The memory rows were measured
**2026-10-25** with codex 0.164.0, claude-code 2.1.310, agy 1.4.7 and have not been
re-measured since the bump:

| Measurement | Value |
|---|---|
| Image size (`runtime` target) | 752 MB (`docker image inspect`, 2026-12-23) on Docker Desktop's containerd image store; it was 1.76 GB with the Codex and Claude CLIs |
| Daemon container, idle (onWatch + D-Bus + gnome-keyring) | 10.4 MiB |
| `onwatch` process RSS | 23.3 MB |
| `gnome-keyring-daemon` RSS | 8.3 MB |
| `dbus-daemon` RSS | 2.4 MB |
| `agy` binary on disk | 273 MB |
| Peak RSS of one `agy --version` | 134 MB (agy 1.1.11, 2026-08-10; not re-measured) |

The daemon limit is **768M**: with CLI polling the daemon keeps up to two `agy`
sessions warm for five minutes by default. Each warm process costs roughly
190 MiB, with additional memory needed for the daemon and page cache.

On **2026-11-08**, px-debian-210 reported 417.6 MiB used with a 768 MiB limit
and one warm session. This is an observation from the reported deployment,
not a measurement of the new two-session default. Recheck memory after updating;
the extra session trades memory for less startup CPU and disk I/O.

**With no Antigravity account, no `agy` process starts in the daemon and you can
drop that limit to 128M.** Setting `ANTIGRAVITY_SOURCE=ide` does not have this
effect: the image sets `ANTIGRAVITY_AUTH_ROOT`, so the source is ignored and every
account polls through `agy`.

### Multi-account residency cap

`ANTIGRAVITY_MAX_RESIDENT_SESSIONS` caps the process-wide number of managed
`agy` sessions. The default is **2**, allowing the reported two-account workload
to reuse both healthy sessions on each 120-second poll. Accounts use separate
credential homes, so their sessions cannot be shared. More accounts than slots
still cause eviction churn: match the cap to the active account count and
increase the memory budget accordingly. Set it to `1` for the former memory
budget if you accept that tradeoff.

Admission evicts before startup, and a failed launch or readiness check releases
the reservation. Cleanup kills the process tree, closes its PTY, and calls
`Wait()` before releasing the slot. This applies to eviction, idle timeout,
unhealthy sessions, failed readiness, and shutdown, preventing zombie children.
The overlay also sets `pids_limit: 256` as a backstop. Deploy it with the cleanup
fix; applying that limit to the old leaking image can break polling within hours.

After deploying, restart/recreate the container once to clear existing zombies.
Check over several poll cycles:

```bash
docker exec onwatch sh -c 'ps -eo stat,comm | awk '\''$1 ~ /^Z/ && $2 == "agy" {n++} END {print n+0}'\'''
docker stats --no-stream --format '{{.Name}} mem={{.MemUsage}} pids={{.PIDs}}' onwatch
docker logs --since 10m onwatch 2>&1 | grep -c 'session evicted'
```

Expect zero zombie `agy` processes, a stable PID count, and no evictions during
healthy polling when the cap covers all active accounts. Monitor memory with
real authenticated sessions before reducing the limit. The checked-in Compose
files omit `--debug`; remove `command: ["--debug"]` from any local override too.

The 512M on the `agy-login` service is a ceiling for the interactive TUI and has
**not** been profiled - that flow needs a terminal, so it was not measured.
Treat it as a ceiling, not a requirement.

Reproduce any of this:

```bash
docker image inspect onwatch:latest --format '{{.Size}}'
docker stats --no-stream onwatch                # daemon steady state
docker stats --no-stream                        # during an active login
```

Re-measure after bumping the pinned CLI, and record the date and versions with the
numbers: upstream native binaries change materially between releases.

---

## Troubleshooting

**`no such service: agy-login`** - Compose is not loading the override. Set
`COMPOSE_FILE` in `.env` or pass both `-f` flags. See [Quick start](#quick-start).

**`onwatch: refusing to run '<command>'` (exit 64)** - the command is not on the
allowlist. That is intentional; see [The command allowlist](#the-command-allowlist).
Use the `agy-login` service.

**`couldn't access control socket: .../keyring/control`** - harmless. gnome-keyring
logs this while probing for an existing daemon before starting its own.

**Login succeeds but onWatch shows no data** - check that polling is on for the
account in the dashboard settings, then look for `agy` errors in
`docker compose logs onwatch`.

**`quota service did not become ready`** - the log line names the account and the
last check that failed:

| Last check | Meaning |
|---|---|
| `quota endpoint ... HTTP 500 (internal), agy is not signed in` | The daemon's `agy` has no usable login. Run `agy-login` for that account again. |
| `quota endpoint ... HTTP <status>` | `agy` is up but its quota service refused the call. |
| `API probe of ports [...]` | `agy` is listening, but no port answered like its language server. |
| `port discovery` | `agy` has not opened a port yet, or was too slow to start. |
| `agy exited early (...)` | The process ended by itself. `signal: killed` usually means the memory limit. |

`agy` also keeps its own log per account. This shows which credential storage each
account used, in both the login and the daemon runs:

```bash
docker compose exec onwatch sh -c 'grep -h "token storage\|eyring" /auth/antigravity/*/.gemini/antigravity-cli/log/*.log'
```

If logging in again does not help and the login run used the keyring, suspect that
the daemon cannot read that session. This has not been tested with a real login.
**An empty `default` Antigravity account you never logged in to** - earlier images
created it from empty legacy volumes. Delete its folder and it stays gone:
`docker compose exec onwatch rm -r /auth/antigravity/default`.

**Credential files unwritable** - the entrypoint chowns the credential dirs to
65532 at start, which requires the container to start as root. If you override
`user:` in Compose, that step is skipped.

**Debugging the daemon** - unlike the stock distroless image, this one has a shell:
`docker compose exec onwatch bash`.

---

## Known limitations

- **The Debian base image is not pinned by digest.** Pinning it would freeze
  security updates unless the repository adopts a regular refresh process.
- **Login TUI memory is unmeasured.** See
  [Measured resource budget](#measured-resource-budget).
- **The image is large** because of `agy`, Debian, D-Bus, gnome-keyring, and
  `libsecret-tools`. If you do not need Antigravity, the stock distroless image is
  the smaller option.
