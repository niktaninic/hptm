#!/bin/sh
# deploy: pulls main from git, builds, restarts the container and waits until it is up.
# run it on the server in the repo dir. data in ./data stays untouched.
set -e
cd "$(dirname "$0")/.."
echo "== $(date '+%F %T') deploying HPTM"
[ -f .env ] || { echo "✗ no .env – copy .env.example to .env and fill it in"; exit 1; }
set -a; . ./.env; set +a
if [ -n "${PB_ADMIN_PASSWORD:-}" ] && [ ${#PB_ADMIN_PASSWORD} -lt 10 ]; then
  echo "✗ PB_ADMIN_PASSWORD is shorter than 10 chars – PocketBase won't take it"; exit 1
fi
git fetch --quiet origin main
git merge --ff-only origin/main
echo "version: $(git log --oneline -1)"
mkdir -p data/pb
export GIT_SHA="$(git rev-parse --short HEAD)" BUILT_AT="$(date -Iseconds)"
docker compose build --pull
docker compose up -d --remove-orphans
docker image prune -f >/dev/null 2>&1 || true
docker builder prune -f --filter until=168h >/dev/null 2>&1 || true
printf "waiting for start"
for i in $(seq 1 40); do
  if wget -qO- "http://127.0.0.1:${PORT:-8090}/api/health" >/dev/null 2>&1 || curl -fsS "http://127.0.0.1:${PORT:-8090}/api/health" >/dev/null 2>&1; then
    echo " ✓ up on port ${PORT:-8090}"; exit 0
  fi
  printf "."; sleep 1
done
echo " ✗ not responding"; docker compose logs --tail=50 pb; exit 1
