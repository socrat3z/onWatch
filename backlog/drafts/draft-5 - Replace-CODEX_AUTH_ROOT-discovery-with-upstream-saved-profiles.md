---
id: DRAFT-5
title: Replace CODEX_AUTH_ROOT discovery with upstream saved profiles
status: Draft
assignee: []
created_date: '2026-12-23T09:03:00Z'
labels:
  - fork-delta
dependencies: []
---

## Description

<!-- SECTION:DESCRIPTION:BEGIN -->
Severity S2. Upstream saved profiles already support several Codex accounts, and the image no longer ships the Codex CLI. Import each native login with `onwatch codex profile save <name> --auth-file <path>`, then remove the scanner and its write-back helpers.

Done when all accounts poll and refresh from profiles, row IDs and history survive, the default alias still works, and only one process refreshes each login.

Source: fork delta review of 2026-10-29 (docs/FORK_DELTA_MULTI_ANGLE_REVIEW.md, removed 2026-12-23, still in git history), item P4.3.
<!-- SECTION:DESCRIPTION:END -->
