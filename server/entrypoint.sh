#!/bin/sh
set -e
# volume data may come from an old image (root) or be freshly created by docker - hand it over to hptm
if [ "$(id -u)" = 0 ]; then
  [ "$(stat -c %u /pb/pb_data)" = 10001 ] || chown -R hptm:hptm /pb/pb_data
  RUN="su-exec hptm"
else
  RUN=""
fi
# admin account (hptm panel and the fallback pocketbase panel /_/) from .env
if [ -n "$PB_ADMIN_EMAIL" ] && [ -n "$PB_ADMIN_PASSWORD" ]; then
  $RUN /pb/hptm superuser upsert "$PB_ADMIN_EMAIL" "$PB_ADMIN_PASSWORD" --dir=/pb/pb_data >/dev/null
fi
exec $RUN /pb/hptm serve --http=0.0.0.0:8090 --dir=/pb/pb_data
