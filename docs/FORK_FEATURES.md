# Fork features and upstream overlap

This inventory compares [upstream v2.15.1](https://github.com/onllm-dev/onWatch/tree/c74475b8a06c5a366575bef0a45225d86e0a6dae) (`c74475b`) with `fork-overlay`, including local changes since `d68f4f8`. See the [architecture guidelines](FORK_ARCHITECTURE_GUIDELINES.md) for the adoption process.

## Where to use upstream

| Feature | What upstream already provides | What the fork still maintains | Recommendation |
|---|---|---|---|
| Claude accounts | Login discovery, saved profiles, OAuth rotation, account schema and picker | The image links a legacy default login. Home shows the primary Claude account. | Keep upstream in charge of credentials and accounts. Retain the link for existing volumes. |
| Codex accounts | Profile import, identity matching, polling, refresh coordination and picker | `CODEX_AUTH_ROOT` watches native account directories and writes rotated tokens to their files. | Prefer saved profiles for new setups. Migrate existing homes before retiring discovery. |
| Codex, MiniMax and Alibaba dashboard | Per-account usage, visibility, selection and combined responses | Home groups profiles into compact cards. Codex and MiniMax apply visibility before building account payloads and display aliases. | Keep grouping in the UI and share upstream account builders. |
| Antigravity CLI | Warm process, readiness probe, CSRF, terminal draining, idle shutdown and child reaping | Account homes, process budget and Linux port discovery | Keep the account and container extensions. |
| Antigravity accounts | Single-account IDE and CLI polling | Named CLI logins, separate history, picker and aliases | Retain account scoping until upstream supports multiple independent logins. |
| Combined dashboard | All view with mini-charts, insights, collapse controls and chart failure indicators | Home prioritizes current quotas, groups accounts and ages stored snapshots. | Keep compact Home while that experience is wanted. Reuse upstream detail views. |
| OpenRouter | Key usage and limits | Account-wide credits, usage and balance when the key permits | Keep the additional balance fields. A key limit cannot establish account balance. |
| Quota starters | Codex and Claude can start idle windows. | Chosen-time scheduling exists only in a [proposal](plans/QUOTA_WINDOW_PRIMER_MULTI_ANGLE_REVIEW.md). | Use upstream starters. Do not build another idle-window starter. |
| Test isolation | `internal/testutil/testhome` | Loopback bindings and platform-specific test fixes | Use upstream home isolation helpers throughout. |

## Upstream behavior adopted

- **Antigravity terminal output.** The managed runner in `internal/api/antigravity_cli.go` drains the pseudo-terminal to `io.Discard`. Login prompts and terminal text stay out of daemon logs. Readiness failures still reach the agent.
- **Codex credentials.** Global discovery and explicit native homes share one file reader and upstream's `CodexTokenExpiry` in `internal/api/codex_credentials.go`. Only global discovery can fall back to OpenCode or `CODEX_TOKEN`.
- **Combined account responses.** Home, history and insights use the Codex and MiniMax account builders in `internal/web/handlers.go`. They skip hidden accounts before loading quotas. The menubar still receives unfiltered accounts and individual read outcomes. Home keeps a single visible account flat and omits fully hidden providers. `internal/web/accounts_overlay.go` retains Antigravity-specific discovery and shared response formatting.

## Remaining Codex migration

Upstream supports `onwatch codex profile save <name> --auth-file <absolute-path>` and `profile refresh`. Import copies credentials into a saved profile. It does not watch the source directory. Verify the default login, stable account IDs, existing history, relogin and token rotation with a single refresh owner. Then retire the scanner, native write-back, image defaults and volume instructions together. See [Codex setup](CODEX_SETUP.md) and [multi-account setup](MULTI_ACCOUNT.md).

## What remains specific to the fork

### Container and account discovery

- [The optional image](WITH_USER_ENV.md) uses Debian, a pinned `agy` binary, D-Bus and GNOME Keyring. The isolated `agy-login` service mounts only Antigravity credentials. The daemon also supports existing Codex and Claude volumes. Neither the Codex CLI nor the Claude CLI ships in this image.
- `Dockerfile.with-user-env`, `docker-compose.override-with-user-env.yml` and `docker-entrypoint-with-user-env.sh` define the image, mounts, login allowlist and legacy migration. The workflow in `.github/workflows/with-user-env.yml` covers dispatch and image checks. Image tasks live in `mise.toml`.
- `internal/agent/codex_agent_manager_overlay.go` discovers `<CODEX_AUTH_ROOT>/<alias>/auth.json`. Saved profiles take precedence on startup when names collide. [Claude accounts](ANTHROPIC_ACCOUNTS.md) follow upstream's separate account model.
- `ANTIGRAVITY_AUTH_ROOT` selects CLI polling for named homes. `internal/account/` validates directory names. `internal/agent/antigravity_agent_manager.go` manages discovery and removal. `internal/web/accounts_overlay.go` exposes account presentation and alias changes through `/api/accounts`.
- The CLI runner serializes polls and defaults to two resident sessions. `ANTIGRAVITY_MAX_RESIDENT_SESSIONS` changes the cap. The agent skips CLI attempts after consecutive failures. Linux discovery in `internal/api/antigravity_procports.go` includes descendant processes and works without `ss` or `netstat`.
- Separate home and runtime directories alone do not prove independent keyring identities. Verify two distinct logins across a restart before relying on that isolation. See [Antigravity setup](ANTIGRAVITY_SETUP.md).

### Storage, alerts and provider behavior

- `internal/store/fork_schema_overlay.go` adds Antigravity account columns, indexes and backfills, plus OpenRouter balance columns. `internal/store/store.go` also enables immediate SQLite transactions and normalizes older Antigravity timestamps. Keep existing account history when changing discovery.
- Upstream already namespaces notification keys by account. `internal/notify/notify.go` resolves the actual default account and display alias, with separate handling for Claude. `internal/metrics/metrics.go` reports active Codex, MiniMax and Antigravity accounts and labels Antigravity series by account.
- DeepSeek and Moonshot distinguish missing snapshots from zero balances. OpenRouter reads `/api/v1/key` and optionally `/api/v1/credits`. Key usage can still be stored when credits access fails.
- `internal/agent/backoff.go` and `backoff_overlay.go` add capped poll skips after rate limits for DeepSeek, Kimi, Moonshot, OpenRouter and OpenCode Go. Upstream's rate-limit errors and poll health reporting alone do not schedule these skips.

### Dashboard and maintenance

- `internal/web/dashboard_tabs.go` puts Home first when the combined view is available. The route still uses `provider=both`. `internal/web/frontend/legacy.js` renders compact metrics. Home skips chart history and deep insights. Provider pages retain those details.
- `internal/web/static/fork_overlay.js` and `fork_overlay.css` provide the Antigravity picker, alias dialog, grouped account widgets, countdowns, freshness banner and grid layout. The oldest visible account determines grouped freshness. A missing `snapshotAt` is treated as missing data.
- Other changes include Windows loopback defaults, Codex profile directory validation, `./app.sh --integration`, `make integration` and line-ending rules in `.gitattributes`.

## Dashboard loading

Home requests integration counts separately from quotas and offers a retry after a failed first load. Codex, MiniMax and Antigravity current cards use lighter summaries. Antigravity defers history tables until they approach the viewport and scopes insights and summaries to the selected account. Alibaba and Zenmux report stored snapshot times for freshness.
