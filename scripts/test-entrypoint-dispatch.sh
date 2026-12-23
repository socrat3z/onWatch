#!/bin/sh
# Contract tests for the with-user-env entrypoint's agy allowlist.
#
# These validate Docker packaging behaviour rather than Go behaviour, so they
# live outside `go test`. They need no Docker and no root: the entrypoint checks
# its arguments before any privileged work and honours ONWATCH_ENTRYPOINT_DRY_RUN.
#
#   ./scripts/test-entrypoint-dispatch.sh
set -u

entrypoint="$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)/docker-entrypoint-with-user-env.sh"
failures=0

run() {
  ONWATCH_ENTRYPOINT_DRY_RUN=1 sh "$entrypoint" "$@" 2>/dev/null
}

# expect_ok <expected stdout> <args...>
expect_ok() {
  want="$1"
  shift
  got="$(run "$@")"
  status=$?
  if [ "$status" -ne 0 ] || [ "$got" != "$want" ]; then
    echo "FAIL: '$*' -> status=$status out='$got' (want status=0 out='$want')" >&2
    failures=$((failures + 1))
  else
    echo "ok:   $* -> $got"
  fi
}

# expect_rejected <args...>
expect_rejected() {
  got="$(run "$@")"
  status=$?
  if [ "$status" -ne 64 ]; then
    echo "FAIL: '$*' -> status=$status out='$got' (want status=64)" >&2
    failures=$((failures + 1))
  else
    echo "ok:   $* -> rejected (64)"
  fi
}

echo "== allowlisted login command =="
expect_ok "cli: agy"                          agy

echo "== agentic agy invocations are refused =="
expect_rejected agy --help
expect_rejected agy install
expect_rejected agy plugin list

echo "== account validation =="
ONWATCH_LOGIN_ACCOUNT=work expect_ok "cli: agy" agy
ONWATCH_LOGIN_ACCOUNT=personal_2 expect_ok "cli: agy" agy
ONWATCH_LOGIN_ACCOUNT=../escape expect_rejected agy
ONWATCH_LOGIN_ACCOUNT=UPPER expect_rejected agy
# wo/../../etc previously passed: the old glob [a-z0-9][a-z0-9_-]* only
# constrains its first two characters, so a trailing path-traversal segment
# slipped through and became $HOME for the login CLI.
ONWATCH_LOGIN_ACCOUNT="wo/../../etc" expect_rejected agy
ONWATCH_LOGIN_ACCOUNT="ab/cd" expect_rejected agy
ONWATCH_LOGIN_ACCOUNT="a.b" expect_rejected agy
ONWATCH_LOGIN_ACCOUNT="aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" expect_rejected agy
ONWATCH_LOGIN_ACCOUNT="" expect_rejected agy

echo "== non-CLI arguments still reach the daemon =="
expect_ok "onwatch: "                         # bare daemon start
expect_ok "onwatch: --version"                --version
expect_ok "onwatch: serve"                    serve
# onWatch's own `codex` subcommand, no longer shadowed by a bundled CLI.
expect_ok "onwatch: codex profile save work"  codex profile save work


# The dry-run exits before dispatch, so the daemon's credential wiring cannot be
# observed through the argument contract. Assert it structurally instead: stock
# Anthropic auth reads $HOME/.claude, so a default login left in the claude-auth
# volume must still be linked there.
echo
echo "== daemon reads an existing default Claude login through \$HOME/.claude =="
expect_source() {
  want="$1"
  if grep -qF -- "$want" "$entrypoint"; then
    echo "ok:   entrypoint contains: $want"
  else
    echo "FAIL: entrypoint is missing: $want" >&2
    failures=$((failures + 1))
  fi
}
expect_source 'ln -sfn /auth/claude/default/.claude "$HOME/.claude"'
expect_source 'exec /usr/local/bin/agy'

echo
echo "== former volume layouts are migrated once, and only when they hold a login =="
eval "$(sed -n '/^migrate_once() {/,/^}/p' "$entrypoint")"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
check() {
  what="$1"
  shift
  if "$@"; then
    echo "ok:   $what"
  else
    echo "FAIL: $what" >&2
    failures=$((failures + 1))
  fi
}
mkdir -p "$tmp/legacy" "$tmp/auth"
migrate_once "$tmp/legacy" "$tmp/auth/default/.gemini" "$tmp/auth/.migrated"
check "an empty legacy volume creates no default account" test ! -e "$tmp/auth/default"
check "an empty legacy volume leaves migration pending" test ! -e "$tmp/auth/.migrated"
migrate_once "$tmp/missing" "$tmp/auth/default/.gemini" "$tmp/auth/.migrated"
check "an unmounted legacy volume leaves migration pending" test ! -e "$tmp/auth/.migrated"
echo login > "$tmp/legacy/token"
migrate_once "$tmp/legacy" "$tmp/auth/default/.gemini" "$tmp/auth/.migrated"
check "an existing login is copied to default" test -f "$tmp/auth/default/.gemini/token"
check "the original stays as a recovery copy" test -f "$tmp/legacy/token"
rm -rf "$tmp/auth/default"
migrate_once "$tmp/legacy" "$tmp/auth/default/.gemini" "$tmp/auth/.migrated"
check "a deleted default account stays deleted" test ! -e "$tmp/auth/default"
mkdir -p "$tmp/kept/default"
echo current > "$tmp/kept/default/auth.json"
echo old > "$tmp/kept/auth.json"
migrate_once "$tmp/kept/auth.json" "$tmp/kept/default/auth.json" "$tmp/kept/.migrated"
check "an existing default login is not overwritten" grep -q current "$tmp/kept/default/auth.json"
echo
if [ "$failures" -ne 0 ]; then
  echo "$failures check(s) failed" >&2
  exit 1
fi
echo "all entrypoint dispatch checks passed"
