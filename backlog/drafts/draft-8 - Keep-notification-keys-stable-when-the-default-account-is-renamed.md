---
id: DRAFT-8
title: Keep notification keys stable when the default account is renamed
status: Draft
assignee: []
created_date: '2026-12-23T09:03:00Z'
labels:
  - fork-delta
dependencies: []
---

## Description

<!-- SECTION:DESCRIPTION:BEGIN -->
Severity S3. defaultAccountID in internal/notify/notify.go looks up the row named 'default'. After that row is renamed and the daemon restarts, its key changes from `quota` to `1:quota`, so alerts can repeat.

Done when keys survive a rename and restart, including MiniMax keys written by stock onWatch.

Source: fork delta review of 2026-10-29 (docs/FORK_DELTA_MULTI_ANGLE_REVIEW.md, removed 2026-12-23, still in git history), item P3.5.
<!-- SECTION:DESCRIPTION:END -->
