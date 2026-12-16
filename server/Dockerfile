# serwer HPTM: PocketBase budowany ze źródeł (wersja w go.mod) + liczenie tras i przebiegów + panel www.
# kontekst budowania: korzeń repo (docker-compose.yml).
FROM node:22-alpine AS panel
WORKDIR /panel
COPY panel/package.json panel/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY panel/ ./
RUN npm run build

FROM golang:1.27-alpine AS build
WORKDIR /src
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ ./
ARG GIT_SHA=dev
ARG BUILT_AT=
RUN CGO_ENABLED=0 go build -tags timetzdata -trimpath -ldflags="-s -w -X main.version=${GIT_SHA} -X main.builtAt=${BUILT_AT}" -o /hptm .

# program do wycinania mapy z buildu Protomaps (pmtiles extract)
FROM golang:1.27-alpine AS pmtiles
RUN GOBIN=/out go install github.com/protomaps/go-pmtiles@v1.31.2

# czcionki i ikony mapy (Protomaps basemaps-assets) - tylko to, czego używają nasze style
FROM alpine:3.25 AS assets
RUN apk add --no-cache tar && wget -qO- https://github.com/protomaps/basemaps-assets/archive/refs/heads/main.tar.gz \
    | tar xz -C /tmp --wildcards 'basemaps-assets-main/fonts/Noto Sans Regular/*' \
        'basemaps-assets-main/fonts/Noto Sans Medium/*' 'basemaps-assets-main/fonts/Noto Sans Italic/*' \
        'basemaps-assets-main/sprites/v4/*' \
 && mv /tmp/basemaps-assets-main /assets

FROM alpine:3.25
ENV TZ=Europe/Warsaw
# serwer chodzi jako zwykły użytkownik. root jest tylko na start w entrypoincie (poprawia właściciela danych
# z wolumenu, potem su-exec i do widzenia)
RUN apk add --no-cache su-exec tzdata \
 && addgroup -S -g 10001 hptm && adduser -S -D -H -u 10001 -G hptm hptm \
 && mkdir -p /pb/pb_data && chown hptm:hptm /pb/pb_data
WORKDIR /pb
COPY --from=build /hptm /pb/hptm
COPY --from=panel /panel/dist /pb/pb_public
COPY --from=pmtiles /out/go-pmtiles /pb/pmtiles
COPY --from=assets /assets /pb/map-assets
COPY server/entrypoint.sh /pb/entrypoint.sh
RUN chmod +x /pb/entrypoint.sh
EXPOSE 8090
HEALTHCHECK --interval=30s --timeout=5s CMD wget -qO- http://127.0.0.1:8090/api/health >/dev/null || exit 1
ENTRYPOINT ["/pb/entrypoint.sh"]
