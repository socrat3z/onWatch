#!/bin/sh
set -eu

# The bundled agy CLI is a full agentic CLI, so the only invocation accepted here
# is the bare one that runs its interactive OAuth login. Two layers matter:
#   1. This allowlist, which bounds what the CLI can be asked to do.
#   2. The one-shot agy-login service in
#      docker-compose.override-with-user-env.yml, which runs it without .env
#      and without /data. Prefer it over `run --rm onwatch agy`.
#
# Antigravity has no login subcommand: `agy` authenticates on first run and
# logs out through the in-TUI /logout command.
#
# Validate the account before any privileged work or dry-run dispatch so a bad
# alias can never create filesystem state. This account becomes $HOME for the
# login CLI below, so it is checked against the exact same character set as
# account.ValidateName (internal/account/account.go) - keep both in sync.
#
# A single glob cannot do this safely: `[a-z0-9][a-z0-9_-]*` only constrains
# its first two characters - the trailing `*` matches any string, slashes and
# dots included, once shell globbing (not regex) is in play. Path traversal
# like `wo/../../etc` passes that check and becomes $HOME. Splitting into an
# explicit reject-anything-outside-the-set pass plus a first-character/length
# check closes that.
# Single-dash expansion: only an *unset* ONWATCH_LOGIN_ACCOUNT falls back to
# "default". An explicitly empty value is treated as invalid input below
# rather than silently becoming "default".
account="${ONWATCH_LOGIN_ACCOUNT-default}"
case "$account" in
  '')
    echo "onwatch: invalid login account '$account'" >&2
    exit 64
    ;;
esac
if [ "${#account}" -gt 32 ]; then
  echo "onwatch: invalid login account '$account'" >&2
  exit 64
fi
case "$account" in
  *[!a-z0-9_-]*)
    echo "onwatch: invalid login account '$account'" >&2
    exit 64
    ;;
esac
case "$account" in
  [a-z0-9]*) ;;
  *)
    echo "onwatch: invalid login account '$account'" >&2
    exit 64
    ;;
esac

# Checked before any privileged work so scripts/test-entrypoint-dispatch.sh can
# exercise it as an ordinary user with ONWATCH_ENTRYPOINT_DRY_RUN=1.
case "${1:-}" in
  agy)
    if [ "$*" != "agy" ]; then
      echo "onwatch: refusing to run '$*'" >&2
      echo "onwatch: the bundled agy CLI accepts only the bare 'agy' command" >&2
      exit 64
    fi
    if [ "${ONWATCH_ENTRYPOINT_DRY_RUN:-}" = "1" ]; then
      echo "cli: $*"
      exit 0
    fi
    ;;
  *)
    if [ "${ONWATCH_ENTRYPOINT_DRY_RUN:-}" = "1" ]; then
      echo "onwatch: $*"
      exit 0
    fi
    ;;
esac

case "${1:-}" in
  agy) target_home="/auth/antigravity/$account" ;;
  *) target_home=/home/nonroot ;;
esac

# Named Docker volumes are initially root-owned. The Antigravity CLI writes its
# profile and GNOME Keyring its encrypted session state below HOME; the codex
# and claude volumes hold credential files that onWatch reads and refreshes.
mkdir -p /data /auth/codex /auth/claude /auth/antigravity /tmp/onwatch-runtime/antigravity
# Copy a login from the former one-account volume layouts, once. The old files
# stay as a recovery copy, so without the marker a deleted `default` account
# would come back on the next start. An empty source is skipped: Docker creates
# the legacy mounts on a fresh install too, and copying one would register a
# `default` account nobody logged in to.
migrate_once() {
  src="$1" dst="$2" marker="$3"
  if [ -e "$marker" ] || [ ! -e "$src" ]; then return 0; fi
  if [ -d "$src" ] && [ -z "$(ls -A "$src")" ]; then return 0; fi
  if [ ! -e "$dst" ]; then
    mkdir -p "$(dirname "$dst")"
    cp -a "$src" "$dst"
  fi
  touch "$marker"
}
migrate_once /auth/codex/auth.json /auth/codex/default/auth.json /auth/codex/.migrated
migrate_once /auth/claude/.credentials.json /auth/claude/default/.claude/.credentials.json /auth/claude/.migrated
migrate_once /legacy/antigravity-profile /auth/antigravity/default/.gemini /auth/antigravity/.migrated-profile
migrate_once /legacy/antigravity-keyring /auth/antigravity/default/.local/share/keyrings /auth/antigravity/.migrated-keyring
# The login CLI gets $HOME=$target_home. Only the store roots exist at this
# point, so the per-account directory has to be created here: the CLIs assume
# an existing HOME and fail before the login prompt when it is missing.
mkdir -p "$target_home"
chown -R nonroot:nonroot /data /auth /tmp/onwatch-runtime

exec gosu nonroot sh -c '
  set -eu

  export HOME="'$target_home'"
  export XDG_RUNTIME_DIR="/tmp/onwatch-runtime/antigravity/'$account'"
  mkdir -p "$XDG_RUNTIME_DIR"
  chmod 0700 "$XDG_RUNTIME_DIR"

  if [ -z "${DBUS_SESSION_BUS_ADDRESS:-}" ]; then
    export DBUS_SESSION_BUS_ADDRESS="$(dbus-daemon --session --fork --print-address=1)"
  fi

  # agy uses the Linux Secret Service for its encrypted OAuth session.
  # Starting it here makes both `onwatch` and the agy-login service operate
  # against the same container-local credential store.
  eval "$(gnome-keyring-daemon --start --components=secrets)"

  export CODEX_HOME=/auth/codex/default

  if [ "${1:-}" = "agy" ]; then
    exec /usr/local/bin/agy
  fi

  # A default Claude login made by an earlier image lives under
  # /auth/claude/default/.claude. Stock Anthropic auth reads $HOME/.claude, so
  # point the daemon home at it when it exists. $HOME is container-local, so
  # replacing a stray real directory is safe.
  if [ -d /auth/claude/default/.claude ]; then
    if [ ! -L "$HOME/.claude" ]; then rm -rf "$HOME/.claude"; fi
    ln -sfn /auth/claude/default/.claude "$HOME/.claude"
  fi

  exec /app/onwatch "$@"
' -- "$@"
