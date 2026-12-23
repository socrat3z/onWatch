---
id: DRAFT-4
title: Prove each Antigravity account uses its own login
status: Draft
assignee: []
created_date: '2026-12-23T09:02:59Z'
labels:
  - fork-delta
dependencies: []
---

## Description

<!-- SECTION:DESCRIPTION:BEGIN -->
Severity S2. Named agy accounts get their own HOME but share the daemon's D-Bus and keyring variables (accountCLIEnv in internal/agent/antigravity_overlay.go), so separate identities are assumed, not proven.

Done when two logins keep their own identity and quotas after a restart and an eviction, an invalid login cannot reuse a sibling's identity, and a failed login shows what to do next. Needs an opt-in live check with isolated accounts.

Source: fork delta review of 2026-10-29 (docs/FORK_DELTA_MULTI_ANGLE_REVIEW.md, removed 2026-12-23, still in git history), item P4.12.
<!-- SECTION:DESCRIPTION:END -->
