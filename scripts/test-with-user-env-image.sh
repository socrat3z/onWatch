#!/usr/bin/env bash
# Smoke checks for the with-user-env image. Complements
# scripts/test-entrypoint-dispatch.sh, which needs no Docker.
#
#   ./scripts/test-with-user-env-image.sh            # host arch only
#   ./scripts/test-with-user-env-image.sh --all-arch # + a cross build for the other arch
#
# Set ONWATCH_SKIP_BUILD=1 when onwatch-with-user-env:test is already built
# and only the checks should run.
#
# The cross build is build-only: it proves the TARGETARCH mapping resolves real
# artifacts and checksums. It needs emulation for the other arch (Docker Desktop
# has it built in); CI runs these checks on a native runner per arch instead.
set -euo pipefail

# Git Bash / MSYS rewrites arguments that look like absolute Unix paths into
# Windows paths, which mangles every in-container path handed to docker.
export MSYS_NO_PATHCONV=1
export MSYS2_ARG_CONV_EXCL='*'

cd "$(dirname "$0")/.."

image=onwatch-with-user-env:test
all_arch=0
[[ "${1:-}" == "--all-arch" ]] && all_arch=1

host_arch=$(docker version --format '{{.Server.Arch}}')
case "$host_arch" in
  amd64) other_arch=arm64 ;;
  arm64) other_arch=amd64 ;;
  *) echo "unsupported host arch: $host_arch" >&2; exit 1 ;;
esac

if [[ "${ONWATCH_SKIP_BUILD:-0}" == "1" ]]; then
  echo "== reusing prebuilt $image =="
  docker image inspect "$image" >/dev/null
else
  echo "== building runtime for linux/$host_arch =="
  docker build --target runtime -f Dockerfile.with-user-env -t "$image" .
fi

echo "== image size =="
docker image inspect "$image" --format '{{.Size}} bytes'

echo "== bundled CLI is the pinned binary =="
docker run --rm --entrypoint /usr/local/bin/agy "$image" --version

echo "== CLIs and runtimes that must not be in the image =="
for path in /opt/provider-cli /usr/local/bin/codex /usr/local/bin/claude \
            /usr/local/bin/bun /usr/local/bin/node /usr/local/bin/npm; do
  if docker run --rm --entrypoint /bin/sh "$image" -c "test -e $path"; then
    echo "FAIL: $path present in runtime image" >&2
    exit 1
  fi
  echo "ok:   $path absent"
done

echo "== the daemon ends up as UID 65532 on PID 1 =="
# gosu replaces the root shell, and onwatch then replaces gosu, so PID 1 in a
# running container is onwatch itself under the nonroot account.
docker run --rm "$image" --version >/dev/null
cid=$(docker run -d --rm "$image")
trap 'docker rm -f "$cid" >/dev/null 2>&1 || true' EXIT
for _ in 1 2 3 4 5 6 7 8 9 10; do
  pid1_uid=$(docker exec "$cid" stat -c %u /proc/1 2>/dev/null || true)
  [[ "$pid1_uid" == "65532" ]] && break
  sleep 1
done
if [[ "${pid1_uid:-}" != "65532" ]]; then
  echo "FAIL: PID 1 runs as uid ${pid1_uid:-unknown}, want 65532" >&2
  exit 1
fi
echo "ok:   PID 1 runs as UID 65532"
docker rm -f "$cid" >/dev/null
trap - EXIT

echo "== agentic agy invocations are refused =="
if docker run --rm "$image" agy install >/dev/null 2>&1; then
  echo "FAIL: 'agy install' was not rejected" >&2
  exit 1
fi
echo "ok:   'agy install' rejected"

echo "== a fresh install starts with no Antigravity account =="
vol="onwatch-smoke-$$"
trap 'docker volume rm -f "$vol-auth" "$vol-profile" "$vol-keyring" >/dev/null 2>&1 || true' EXIT
docker run --rm -v "$vol-auth:/auth/antigravity" \
  -v "$vol-profile:/legacy/antigravity-profile" \
  -v "$vol-keyring:/legacy/antigravity-keyring" "$image" --version >/dev/null
if ! docker run --rm -v "$vol-auth:/auth/antigravity" --entrypoint /bin/sh "$image" \
  -c 'test ! -e /auth/antigravity/default'; then
  echo "FAIL: empty legacy volumes created a default Antigravity account" >&2
  exit 1
fi
echo "ok:   no default account created"

echo "== credential dirs are writable by UID 65532 =="
docker run --rm --user 65532 --entrypoint /bin/sh "$image" -c \
  'set -e; for d in /auth/codex /auth/claude /auth/antigravity /tmp/onwatch-runtime/antigravity; do touch "$d/.probe" && rm "$d/.probe"; done'
echo "ok:   all four credential dirs writable"

if [[ "$all_arch" -eq 1 ]]; then
  echo "== cross build for linux/$other_arch (checksum + TARGETARCH mapping) =="
  docker buildx build --platform "linux/$other_arch" --target runtime \
    -f Dockerfile.with-user-env --load=false .
  echo "ok:   linux/$other_arch resolves and verifies"
fi

echo
echo "all with-user-env image checks passed"
