# with-user-env Image

The optional container image that runs provider CLIs inside the container, for the
providers whose quota data needs an interactive OAuth login rather than a static
API key: **Antigravity** (`agy`), **Codex** (`codex`), and **Anthropic** (`claude`).

This is a fork-only addition. The stock `Dockerfile` and `docker-compose.yml` are
untouched, so the default build is still upstream's distroless image.

## Multiple accounts

> The provider-neutral model - discovery, aliases, health, API, metrics, and the
> host (non-container) setup - is documented in
> [Multiple Accounts Per Provider](MULTI_ACCOUNT.md). This section covers the
> container login path only.

Each provider uses a root with one safe, stable credential folder per account.
Choose a lowercase local name such as `work` or `personal`, then use it only for
the one-shot login command:

```bash
docker compose --profile login run --rm -e ONWATCH_LOGIN_ACCOUNT=work codex-login
docker compose --profile login run --rm claude-login   # Claude: see Anthropic for a second account
docker compose --profile login run --rm -e ONWATCH_LOGIN_ACCOUNT=work agy-login
```

Omit `ONWATCH_LOGIN_ACCOUNT` for `default`. Names allow lowercase letters,
numbers, `_`, and `-`, up to 32 characters. The dashboard discovers accounts,
offers a clear account picker, and lets users save a human-friendly display
alias without renaming the credential folder. Removing a folder stops polling
but retains its historical usage as a deleted account.

Existing single-account volumes are copied to `default` on first start and the
original files are retained as a recovery copy. SQLite data is migrated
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
  keeps all of it. Account reconciliation never soft-deletes `default`, because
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
    - [The credential lock](#the-credential-lock)
  - [Antigravity](#antigravity)
  - [Checking and clearing a login](#checking-and-clearing-a-login)
- [The trust boundary](#the-trust-boundary)
  - [Daemon container vs login containers](#daemon-container-vs-login-containers)
  - [The command allowlist](#the-command-allowlist)
  - [Build-time supply chain](#build-time-supply-chain)
  - [Privilege drop](#privilege-drop)
- [Volume reference](#volume-reference)
- [Updating the pinned CLIs](#updating-the-pinned-clis)
- [Testing](#testing)
- [Measured resource budget](#measured-resource-budget)
- [Troubleshooting](#troubleshooting)
- [Known limitations](#known-limitations)

---

## Why this image exists

Most onWatch providers authenticate with an API key from `.env`. Three do not:
their quota endpoints require an OAuth token that only the vendor's own CLI can
mint, through an interactive browser flow.

The default distroless image has no shell and no CLIs, so on a headless host there
is no way to produce those tokens without installing the vendor CLIs on the host
and copying credential files into the container. This image removes that step: it
bundles the three CLIs purely so the login can happen **inside** the container,
writing tokens to a named volume that onWatch then polls.

Polling itself reads token files, not CLIs - with one exception. With
`ANTIGRAVITY_SOURCE=cli`, the daemon spawns `agy` as a subprocess and keeps it warm
for five minutes (`agyDefaultWarmTTL`, `internal/api/antigravity_cli.go`). That
exception drives the memory budget below.

---

## Files

| File | Purpose |
|------|---------|
| `Dockerfile.with-user-env` | Debian-based runtime with the `agy`, `codex`, and `claude` CLIs, D-Bus, and gnome-keyring |
| `docker-compose.override-with-user-env.yml` | One volume per credential store, plus three isolated one-shot login services |
| `docker-entrypoint-with-user-env.sh` | Allowlists the login commands, starts D-Bus and the keyring, then drops to the `nonroot` user |
| `scripts/test-entrypoint-dispatch.sh` | Allowlist contract tests (no Docker required) |
| `scripts/test-with-user-env-image.sh` | Image smoke checks: staged binaries, pruning, UID drop, volume writability |
| `.github/workflows/ci.yml` (`with-user-env-image` job) | Runs both scripts and builds `linux/amd64` + `linux/arm64` |

The image has these build stages:

| Stage | Base | Role |
|-------|------|------|
| `modules`, `frontend` | `golang:1.25-alpine` | Download Go modules and bundle the dashboard JS (same as the stock Dockerfile) |
| `builder` | `golang:1.25-alpine` | Compiles the static onWatch binary (shared with the stock Dockerfile) |
| `cli-installer` | `debian:bookworm-slim` | Throwaway. Downloads and checksums the pinned CLI archives, stages one native binary each |
| `runtime` | `debian:bookworm-slim` | Final image. Debian rather than distroless because the vendor CLIs are glibc binaries needing a Secret Service |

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
every login command below fails with `no such service: codex-login`.

---

## Authenticating

Each provider logs in through its own one-shot service. Build the image once, then
run only the logins you need. Each writes its tokens to a dedicated named volume
and exits; onWatch polls the token files from then on.

```bash
docker compose build onwatch
docker compose --profile login run --rm agy-login     # Antigravity
docker compose --profile login run --rm codex-login   # Codex
docker compose --profile login run --rm claude-login  # Anthropic
```

The three flows are **not** the same. None of them needs a browser in the
container, a published port, or a callback reaching the container.

### Codex

Runs `codex login --device-auth`, the OAuth device flow. The CLI prints a URL and
a short one-time code. Approve the code at `chatgpt.com` from any device with a
browser; the CLI receives its tokens from the server. **Nothing is typed back into
the container.**

Tokens land in `auth.json` inside the `codex-auth` volume. onWatch reads that file
via `CODEX_HOME=/home/nonroot/.codex`.

For a second account, log in again and save it as a profile - see
[Multi-Account Support](CODEX_SETUP.md#multi-account-support-v21112). Profiles live
in `/data/codex-profiles/`, not in the auth volume.

### Anthropic

Runs `claude auth login`. The CLI prints an authorization URL. After you sign in,
the browser cannot reach the CLI's local callback server from inside a container,
so it displays a code instead. **Paste that code back into the container terminal**
at the prompt.

Tokens land in `.credentials.json` inside the `claude-auth` volume, under
`/auth/claude/default/.claude/`.

#### How the daemon reads the login

The daemon uses stock onWatch Anthropic auth, which reads
`$HOME/.claude/.credentials.json`. The entrypoint therefore symlinks the
daemon's `$HOME/.claude` to `/auth/claude/default/.claude` before it starts, and
the daemon refreshes that one login itself.

The `claude-login` service shares no lock with the daemon, so avoid running
`claude auth login` at the same moment the daemon refreshes.

#### More than one Claude account

The daemon reads only the `default` login directly. A second account is added as
an onWatch [profile account](ANTHROPIC_ACCOUNTS.md#profile-accounts), which
onWatch refreshes itself. Log in under its own name, copy that credentials file
into the data directory, and restart:

```bash
docker compose --profile login run --rm -e ONWATCH_LOGIN_ACCOUNT=work claude-login
docker compose exec -u nonroot onwatch sh -c 'mkdir -p /data/anthropic-profiles && cp /auth/claude/work/.claude/.credentials.json /data/anthropic-profiles/work.json'
docker compose restart onwatch
```

Once onWatch refreshes the copy, the file left in `claude-auth` stops working.
To log that account in again, repeat all three steps.

Without an interactive flow in the container, set `ANTHROPIC_TOKEN` (the default
account) or `ANTHROPIC_TOKEN_<NAME>` in `.env` instead.

#### Auto-starting the five-hour session

Upstream's opt-in **Auto-start five-hour session** setting (Beta, off by default,
also `ANTHROPIC_AUTO_START_5H=true`) works in this image, because the image ships
the `claude` CLI. Turning it on makes the daemon container run `claude -p`
itself, with tools, hooks and MCP servers switched off. The entrypoint allowlist
does not cover that call, and the CLI process inherits the daemon's environment,
including the other provider keys from `.env`. Leave it off to keep the CLIs
login-only.

### Antigravity

Runs bare `agy`. Antigravity has **no login subcommand** - it authenticates on
first run. Copy the printed authorization URL into a browser, sign in, paste the
returned code back into the terminal, then exit the CLI.

Its OAuth session lives in the Linux Secret Service rather than a file, which is
why this image carries D-Bus and gnome-keyring and why the service mounts both
`antigravity-profile` and `antigravity-keyring`.

Enable the CLI source in your `.env` before starting the daemon:

```bash
ANTIGRAVITY_ENABLED=true
ANTIGRAVITY_SOURCE=cli
```

To log out, use the in-TUI `/logout` command, or delete the two volumes.

### Checking and clearing a login

Override the service command with any other allowlisted one:

```bash
docker compose --profile login run --rm codex-login  codex login status
docker compose --profile login run --rm codex-login  codex logout
docker compose --profile login run --rm claude-login claude auth status
docker compose --profile login run --rm claude-login claude auth logout
```

---

## The trust boundary

Be precise about this. The two container roles differ, and conflating them
overstates the isolation.

### Daemon container vs login containers

| | `onwatch` daemon | `*-login` containers |
|---|---|---|
| `./onwatch-data:/data` host bind mount | **yes** (inherited from `docker-compose.yml`) | no |
| `env_file: .env` - every provider secret | **yes** | no |
| Published port 9211 | **yes** | no |
| Credential volumes | all four | only its own provider's |

The login services are declared **from scratch** in the override rather than
derived from the `onwatch` service, which is what keeps them clean. A Codex login
cannot read your Anthropic tokens, your `.env`, or `onwatch.db`.

Verify this yourself after any Compose edit - do not take it on faith:

```bash
docker compose -f docker-compose.yml -f docker-compose.override-with-user-env.yml \
  --profile login config
```

Confirm that `/data`, `ports:`, and your `.env` keys appear only under the
`onwatch` service.

### The command allowlist

The entrypoint accepts these and nothing else:

```
agy
codex login --device-auth | codex login status | codex logout
claude auth login | claude auth status | claude auth logout | claude setup-token
```

Every other invocation exits **64** without running - `codex exec`, bare `claude`,
`claude -p`, `claude mcp list`, `agy install`, `agy plugin list`, and so on. These
are full agentic CLIs; unrestricted, one invoked in the daemon container would
inherit every value in `.env` and the writable `/data` mount.

The check runs before any privileged work, which is what makes it testable without
Docker. `scripts/test-entrypoint-dispatch.sh` pins the contract in both directions:
allowlisted commands dispatch, agentic ones are rejected, and non-CLI arguments
still reach the daemon.

Changing the allowlist means changing that test in the same commit.

### Build-time supply chain

Codex and Claude Code are installed as **verified binaries, not packages**:

- Fetched by exact version from the npm registry as release tarballs.
- Each archive SHA-256 checked against a pin in the Dockerfile before unpacking.
- Reduced to its single native binary in the throwaway `cli-installer` stage.
- `TARGETARCH` maps to an exact upstream path - no `find | head -1` heuristics, and
  an unsupported architecture fails the build with a clear message.

No package manager, install script, or dependency lifecycle hook runs at build
time. No Bun, Node, npm, or `node_modules` reaches the final image. Nothing in the
image can install or update a package.

Upstream layout, pinned and guarded by `test -x` assertions:

| Package | Path to binary |
|---|---|
| `@openai/codex-linux-x64` | `vendor/x86_64-unknown-linux-musl/bin/codex` |
| `@openai/codex-linux-arm64` | `vendor/aarch64-unknown-linux-musl/bin/codex` |
| `@anthropic-ai/claude-code-linux-x64` | `claude` |
| `@anthropic-ai/claude-code-linux-arm64` | `claude` |

Codex's `codex-code-mode-host` (67 MB) and its `codex-resources/voice` runtime
(a 39 MB host binary plus bundled GStreamer libraries, about 50 MB in total) are
pruned; a login uses neither. If a new Codex release adds another resource tree,
check whether a login needs it before it ships in the image.

### Privilege drop

Root runs briefly at container start to fix ownership of freshly created named
volumes (Docker creates them root-owned), then `gosu` drops to UID 65532 for the
actual process. `exec` is used throughout, so PID 1 ends up being the real process
and signals propagate correctly.

The CLIs themselves live in `/opt/provider-cli`, root-owned and outside every
writable volume.

Chatty behaviour is off by default: Codex session history via a seeded
`~/.codex/config.toml`, and Claude Code auto-update, telemetry, and non-essential
traffic via environment variables.

---

## Volume reference

One volume per credential store. No source tree, project directory, or host path is
mounted into a login container. Deleting one volume logs out that provider only.

| Volume | Mounted at | Written by | Contents |
|---|---|---|---|
| `antigravity-profile` | `~/.gemini` | `agy` | CLI settings and profile |
| `antigravity-keyring` | `~/.local/share/keyrings` | gnome-keyring | Encrypted OAuth session (Secret Service) |
| `codex-auth` | `~/.codex` | `codex` + entrypoint | See below |
| `claude-auth` | `~/.claude` | `claude` | `.credentials.json` |

### What `codex-auth` actually holds

This is a dedicated Codex **state** directory, not a credentials-only store:

| Path | Written by | Purpose |
|------|-----------|---------|
| `auth.json` | `codex login` | The OAuth tokens onWatch reads |
| `config.toml` | the entrypoint, once | Seeds `history.persistence = "none"` so no session transcripts accumulate |
| other files | the Codex CLI | Anything else the pinned CLI version chooses to write, such as version or cache state |

The seeded config is what keeps the volume small and transcript-free. It is not a
guarantee that `auth.json` is the only file present.

---

## Updating the pinned CLIs

Antigravity is pinned by version and **SHA-512**; Codex and Claude Code are
pinned by version and **SHA-256** in `Dockerfile.with-user-env`. Change a CLI's
version, release locator, and both architecture checksums together in one
reviewable commit.

1. Pick the new version and record both architectures' checksums:

   ```bash
   CODEX_VERSION=0.171.0
   CLAUDE_VERSION=2.1.330
   for u in \
     "https://registry.npmjs.org/@openai/codex/-/codex-${CODEX_VERSION}-linux-x64.tgz" \
     "https://registry.npmjs.org/@openai/codex/-/codex-${CODEX_VERSION}-linux-arm64.tgz" \
     "https://registry.npmjs.org/@anthropic-ai/claude-code-linux-x64/-/claude-code-linux-x64-${CLAUDE_VERSION}.tgz" \
     "https://registry.npmjs.org/@anthropic-ai/claude-code-linux-arm64/-/claude-code-linux-arm64-${CLAUDE_VERSION}.tgz" ; do
     echo "$(curl -sL "$u" | sha256sum | cut -d' ' -f1)  $u"
   done
   ```

   Antigravity publishes the equivalent values in its platform manifests:

   ```bash
   curl -s https://antigravity-cli-auto-updater-974169037036.us-central1.run.app/manifests/linux_amd64.json
   curl -s https://antigravity-cli-auto-updater-974169037036.us-central1.run.app/manifests/linux_arm64.json
   ```

2. Update the applicable `*_VERSION`, release locator, and architecture checksum
   build args. For Antigravity these are `AGY_VERSION`, `AGY_RELEASE_ID`, and the
   two `AGY_SHA512_*` values.
3. Build both architectures: `./scripts/test-with-user-env-image.sh --all-arch`.
4. Read the upstream release notes for changes to authentication, subcommand names,
   or credential paths. **If a login command changed, update the allowlist in
   `docker-entrypoint-with-user-env.sh` and its tests in the same commit.**
   For `agy`, also check that the language server still serves at least one
   readiness probe RPC (`antigravityProbeRPCs` in
   `internal/api/antigravity_client.go`). The smoke test has no credentials, so
   it cannot catch this: agy 1.5.x removed `GetUnleashData`, and polling stalled
   with `quota service did not become ready` until the probe fell back to
   `Heartbeat`/`GetUserStatus`. Quick check:
   `docker run --rm --entrypoint sh <image> -c 'grep -a -c -e Heartbeat -e GetUserStatus /usr/local/bin/agy'`
   must print a non-zero count.
5. Re-measure image size and memory, and update
   [Measured resource budget](#measured-resource-budget) with the new date and
   versions.

Finding the current versions:

```bash
curl -s https://registry.npmjs.org/@openai/codex/latest        | grep -o '"version":"[^"]*"'
curl -s https://registry.npmjs.org/@anthropic-ai/claude-code/latest | grep -o '"version":"[^"]*"'
curl -s https://antigravity-cli-auto-updater-974169037036.us-central1.run.app/manifests/linux_amd64.json
```

---

## Testing

Two scripts, kept out of the Go suite because they validate Docker packaging,
process ownership, and Compose inheritance rather than Go behaviour.

```bash
./scripts/test-entrypoint-dispatch.sh          # no Docker needed, ~1s
./scripts/test-with-user-env-image.sh          # builds and exercises the image
./scripts/test-with-user-env-image.sh --all-arch   # + cross build for the other arch
```

`test-entrypoint-dispatch.sh` covers 24 cases: every allowlisted login command
dispatches, twelve agentic or malformed invocations are rejected with exit 64, and
non-CLI arguments still route to the daemon (including that `codexprofile` is not
treated as a `codex` prefix match).

`test-with-user-env-image.sh` covers: staged binaries report the pinned versions,
Bun/Node/npm/`codex-code-mode-host`/`codex-resources/voice` are absent, PID 1 runs as UID 65532, allowlisted
status commands dispatch while agentic ones are refused, and all four credential
directories are writable by UID 65532. The `--all-arch` cross build is build-only -
it proves the `TARGETARCH` mapping and checksums resolve on both architectures
without needing qemu.

Both run in CI on every push and pull request, alongside a `linux/amd64` +
`linux/arm64` build.

---

## Measured resource budget

Image and binary sizes measured **2026-11-22**, `linux/amd64`, Docker Desktop, with
codex 0.171.0, claude-code 2.1.330, agy 1.5.14. The memory rows were measured
**2026-10-25** with codex 0.164.0, claude-code 2.1.310, agy 1.4.7 and have not been
re-measured since the bump:

| Measurement | Value |
|---|---|
| Image size (`runtime` target) | 1.76 GB (`docker image inspect`) on Docker Desktop's containerd image store (the 2026-08-10 figure of 342 MB came from the classic store and is not comparable) |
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

**With CLI polling disabled (`ANTIGRAVITY_SOURCE=ide`), no managed `agy` process
starts in the daemon and you can drop that limit to 128M.** The default source
`both` also enables CLI polling.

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

The 512M on each `*-login` service is a ceiling for the interactive TUIs and has
**not** been profiled - those flows need a terminal, so they were not measured.
Treat it as a ceiling, not a requirement.

Reproduce any of this:

```bash
docker image inspect onwatch:latest --format '{{.Size}}'
docker stats --no-stream onwatch                # daemon steady state
docker stats --no-stream                        # during an active login
```

Re-measure after bumping a pinned CLI, and record the date and versions with the
numbers: upstream native binaries change materially between releases.

---

## Troubleshooting

**`no such service: codex-login`** - Compose is not loading the override. Set
`COMPOSE_FILE` in `.env` or pass both `-f` flags. See [Quick start](#quick-start).

**`onwatch: refusing to run '<command>'` (exit 64)** - the command is not on the
allowlist. That is intentional; see [The command allowlist](#the-command-allowlist).
Use one of the listed commands, or the matching login service.

**`executable file not found: codex`** - you are on the stock distroless image, not
this one. Same fix as the first entry.

**`couldn't access control socket: .../keyring/control`** - harmless. gnome-keyring
logs this while probing for an existing daemon before starting its own.

**Login succeeds but onWatch shows no data** - confirm the daemon and the login
service point at the same volume, and that the provider is enabled in `.env`
(`ANTIGRAVITY_ENABLED`, `ANTIGRAVITY_SOURCE=cli`, etc.). Check with
`docker compose --profile login run --rm codex-login codex login status`.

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
- **arm64 binaries are checksum-verified but never executed in CI.** The
  cross-architecture job is build-only; running them would need qemu.
- **The image is large** (342 MB) and carries three network-capable agent CLIs plus
  Debian, D-Bus, gnome-keyring, and `libsecret-tools`. That is the cost of
  in-container OAuth. If you can log in on a host and mount credentials, the stock
  distroless image remains the smaller and smaller-attack-surface option.
