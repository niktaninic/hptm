#!/bin/sh
set -e
# konto administratora (panel HPTM i awaryjny panel PocketBase /_/) - z .env
if [ -n "$PB_ADMIN_EMAIL" ] && [ -n "$PB_ADMIN_PASSWORD" ]; then
  /pb/hptm superuser upsert "$PB_ADMIN_EMAIL" "$PB_ADMIN_PASSWORD" --dir=/pb/pb_data >/dev/null
fi
exec /pb/hptm serve --http=0.0.0.0:8090 --dir=/pb/pb_data
