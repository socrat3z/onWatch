---
id: DRAFT-6
title: Rehearse a switch to stock upstream on a copied database
status: Draft
assignee: []
created_date: '2026-12-23T09:03:00Z'
labels:
  - fork-delta
dependencies: []
---

## Description

<!-- SECTION:DESCRIPTION:BEGIN -->
Severity S1 before any switch. Stock Antigravity SQL has no account filter, so a stock poll can close or update cycles of several fork accounts. Rehearse on a copy or synthetic database: reads, writes, resets and rollback. Also check whether old named Anthropic accounts hold history, and reconcile fork_schema_overlay.go if upstream adds Antigravity account columns.

Done when a stock poll cannot change another account's rows and the backup restores cleanly.

Source: fork delta review of 2026-10-29 (docs/FORK_DELTA_MULTI_ANGLE_REVIEW.md, removed 2026-12-23, still in git history), item P1.1, P1.4, P1.6, P4.2 and P4.5.
<!-- SECTION:DESCRIPTION:END -->
