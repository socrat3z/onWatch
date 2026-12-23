# Fork architecture and upstream adoption

Use upstream onWatch as the default implementation. Keep a fork extension when it supplies behavior that the deployment still needs. The [feature inventory](FORK_FEATURES.md) records the current comparison, the remaining differences and proposed removals.

## Decide what to keep

Compare the same user workflow on both branches. Follow it from configuration and credentials through polling, storage, API responses and the displayed result. A matching feature name is only the starting point.

| Evidence | Decision | Example |
|---|---|---|
| Upstream covers the workflow and existing data | Use upstream and remove the duplicate implementation, wiring and obsolete tests. | Claude account discovery and OAuth refresh |
| Upstream covers the common path | Keep only the extra behavior at the point where it differs. | Antigravity's upstream runner plus a shared resident process cap |
| Upstream requires a different source of truth | Document and verify migration before retiring the old path. | Native Codex homes to saved profiles |
| The user experience differs intentionally | Keep that difference close to presentation and share underlying data handling. | Compact Home and upstream provider detail pages |
| Equivalence is unclear | Record the specific check needed before removing the extension. | Account identity after a keyring restart |

Prefer deleting duplicate code over adding another abstraction. Introduce a shared manager, registry or wrapper only when it removes repeated behavior and preserves the existing lifecycle. Use the repository's dispatch style for ordinary additions.

## Where changes belong

**Keep existing upstream functions in their original files.** Edit the existing function where the behavior changes. Extract genuinely new fork logic into a focused helper when it makes the integration easier to follow. Moving an upstream function into an overlay makes subsequent upstream changes harder to merge.

| Area | Existing integration point | Fork responsibility |
|---|---|---|
| Startup | `cmd/onwatch/main.go` | `main_overlay.go` wires the Antigravity account manager. Codex uses the upstream manager. |
| Account discovery | `internal/agent/codex_agent_manager.go` | `codex_agent_manager_overlay.go` handles native homes. `internal/account/` validates and discovers directories. |
| HTTP | `internal/web/server.go` | `registerForkOverlayRoutes(mux, p, handler)` in `server_overlay.go` registers fork routes with the configured base path. Extend existing handlers in place. |
| Storage | `internal/store/store.go` | `migrateForkOverlaySchema()` runs after `migrateSchema()`. Keep fork columns, backfills and indexes in `fork_schema_overlay.go`. |
| Dashboard | `internal/web/frontend/legacy.js` and `internal/web/templates/` | Put fork-only behavior and styles in `internal/web/static/fork_overlay.js` and `fork_overlay.css`. Keep upstream rendering functions in their original source. |
| Tests | Existing package tests and `internal/web/frontend/test/` | Keep tests for user-visible behavior when the implementation changes. Use focused overlay tests for fork-only boundaries. |

Use `*_overlay.go` and `*_overlay_test.go` for new extensions to existing packages where that name helps identify ownership. A small change to an existing function can be easier to maintain than a new extension point. Review the behavior and merge surface instead of counting changed lines.

## Compatibility checks

### Accounts and credentials

- Keep the provider, durable account ID, external identity and display alias distinct. Renaming an alias must preserve history and credential paths. Resolve default accounts through the provider's own rules.
- Follow the same selected account through current quotas, history, insights, summaries, sessions and cycle queries. Verify that a failed switch identifies any retained data from the previous account.
- Preserve the combined API shape for zero, one and several visible accounts. Distinguish an enumeration failure from a successful empty result. Check disabled accounts before building expensive summaries.
- Give each rotating credential one refresh owner. Exercise the default login, a named login, an alias collision, relogin and restart before removing a credential source. Never log tokens or raw authentication prompts.
- Keep the [container login service](WITH_USER_ENV.md) isolated from daemon data and unrelated credentials. A change to the entrypoint allowlist belongs with its dispatch test. Review memory limits together with the resident session cap.

### SQLite and upgrades

- Keep fork migrations idempotent and outside upstream's migration sequence. Use parameterized queries. Filter by account before applying range limits or sampling.
- Check fresh databases, a copied upstream database, a copied fork database and a second open after migration. Include two accounts with the same model name, historical default rows and a removed account.
- Before retiring a schema extension, establish how upstream will read existing records and enforce uniqueness. Test rollback on a copy. Removing the migration call alone cannot restore the old schema.
- Review query costs with accumulated history. Current quota cards should avoid fetching full cycle history. Limit rows before per-row enrichment where the result permits it.

### Dashboard and assets

- Keep `provider=both` and existing account selection keys compatible with saved links and preferences. Optional integrations should load independently of current quotas. Use the existing lazy-loading helper for below-fold tables.
- Distinguish a missing snapshot, a real zero, stale data and a failed request. Use the stored capture time for `snapshotAt`. Check first load, retry, refresh failure, account switching and keyboard navigation.
- Edit dashboard source in `internal/web/frontend/`. The generated `internal/web/static/app.js` is committed. Regenerate it with `./app.sh --generate` after source changes. Never edit the bundle by hand.
- `templates/layout.html` loads the versioned classic overlay after the bundle. The bundle has private scope. Expose only required names through the existing `Object.assign(globalThis, ...)` block in `legacy.js`. Keep `frontend/test/fork_overlay.test.js` aligned with that boundary. Use the configured base path for assets and API requests.

## Compare an upstream revision

Record the branch heads and the merge base before drawing conclusions. Refresh the upstream reference when appropriate. For a read-only review, compare the local reference with `git ls-remote upstream refs/heads/main` and disclose any mismatch.

```sh
git status --short
git rev-parse HEAD upstream/main
git merge-base HEAD upstream/main
git log --oneline HEAD..upstream/main
git diff --stat upstream/main...HEAD
git diff --stat HEAD...upstream/main
git diff --name-status upstream/main HEAD
```

The first three-dot diff shows fork changes since the common ancestor. The reverse shows incoming upstream changes. The two-tip diff shows the differences that remain today. Inspect staged and unstaged work separately. Include untracked tests in the review.

For each overlap, read the upstream implementation, callers and tests alongside the fork. Record what can be removed, what must survive and how to verify it in [FORK_FEATURES.md](FORK_FEATURES.md). Separate incoming upstream changes from downstream cleanup so a regression can be traced to one decision. Update setup guides, environment examples, image defaults and tests together when a workflow changes.

## Verification for implementation changes

Follow [CLAUDE.md](../CLAUDE.md) for the repository workflow. A static review should report which checks remain unverified.

- Use `./app.sh --smoke` for a quick check, `./app.sh --test` for Go coverage and race checks, and `./app.sh --integration` for integration changes. Use `./app.sh --test-frontend` for dashboard changes.
- Use `internal/testutil/testhome.SetTestHome` for individual tests and `SandboxHome` in package setup where discovery runs automatically. Redirect credential overrides to temporary directories. Use synthetic fixtures, loopback listeners and explicit child cleanup.
- Keep live CLI, network and keyring checks opt-in. The image workflow covers `scripts/test-entrypoint-dispatch.sh` and `scripts/test-with-user-env-image.sh`. Successful image checks alone cannot establish that two authenticated accounts remain independent.
- For performance changes, compare time to visible quotas and request counts with integrations enabled, disabled and slow. Check the provider page separately from Home. Record measurements only when collected.
