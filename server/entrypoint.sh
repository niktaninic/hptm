#!/bin/sh
set -e
# dane z wolumenu mogą być po starym obrazie (root) albo świeżo założone przez dockera - oddajemy je hptm
if [ "$(id -u)" = 0 ]; then
  [ "$(stat -c %u /pb/pb_data)" = 10001 ] || chown -R hptm:hptm /pb/pb_data
  RUN="su-exec hptm"
else
  RUN=""
fi
# konto admina (panel hptm i awaryjny panel pocketbase /_/) z .env
if [ -n "$PB_ADMIN_EMAIL" ] && [ -n "$PB_ADMIN_PASSWORD" ]; then
  $RUN /pb/hptm superuser upsert "$PB_ADMIN_EMAIL" "$PB_ADMIN_PASSWORD" --dir=/pb/pb_data >/dev/null
fi
exec $RUN /pb/hptm serve --http=0.0.0.0:8090 --dir=/pb/pb_data
