#!/bin/sh
# wdrożenie: dociąga main z gita, buduje, restartuje kontener i czeka, aż wstanie.
# odpal na serwerze w katalogu repo. dane w ./data zostają nietknięte.
set -e
cd "$(dirname "$0")/.."
echo "== $(date '+%F %T') wdrożenie HPTM"
[ -f .env ] || { echo "✗ brak .env – skopiuj .env.example do .env i uzupełnij"; exit 1; }
set -a; . ./.env; set +a
if [ -n "${PB_ADMIN_PASSWORD:-}" ] && [ ${#PB_ADMIN_PASSWORD} -lt 10 ]; then
  echo "✗ PB_ADMIN_PASSWORD ma mniej niż 10 znaków – PocketBase go nie przyjmie"; exit 1
fi
git fetch --quiet origin main
git merge --ff-only origin/main
echo "wersja: $(git log --oneline -1)"
mkdir -p data/pb
export GIT_SHA="$(git rev-parse --short HEAD)" BUILT_AT="$(date -Iseconds)"
docker compose build --pull
docker compose up -d --remove-orphans
docker image prune -f >/dev/null 2>&1 || true
docker builder prune -f --filter until=168h >/dev/null 2>&1 || true
printf "czekam na start"
for i in $(seq 1 40); do
  if wget -qO- "http://127.0.0.1:${PORT:-8090}/api/health" >/dev/null 2>&1 || curl -fsS "http://127.0.0.1:${PORT:-8090}/api/health" >/dev/null 2>&1; then
    echo " ✓ działa na porcie ${PORT:-8090}"; exit 0
  fi
  printf "."; sleep 1
done
echo " ✗ nie odpowiada"; docker compose logs --tail=50 pb; exit 1
