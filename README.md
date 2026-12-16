# hptm, server

**english** · [polski](README.pl.md)

**hptm** (high speed traveling mock) is fake gps for android, except instead of teleporting your phone to one spot,
it actually *drives* the route. brakes before bends, waits at red lights, overtakes, crawls in traffic at 4:30 pm.
the app lives in its own repo: [niktaninic/hptm-android](https://github.com/niktaninic/hptm-android)
(ready apks under [releases](https://github.com/niktaninic/hptm-android/releases)).

this server does all the dirty work. it finds places, computes the route and simulates the drive second by second.
the phone gets a ready list of samples and just plays it back as its location. on top of that there's a web panel
to drive phones from your computer, and the server hosts the map itself (poland, any country, or none), so nothing
depends on google. panel and app speak english and polish.

![panel: a phone driving Warszawa → Łódź](docs/panel-drive-en.gif)

<img src="docs/panel-phone-en.png" width="300" alt="panel on a phone"> <img src="docs/map-settings-en.png" width="380" alt="map settings">

> ⚠️ for testing your own apps, messing around and learning. not for fooling people, employers or apps whose terms
> forbid fake gps. locations from hptm carry the "mock" flag anyway, we don't hide it.

## what's in here

- `server/engine`: the drive simulation. plain go, no dependencies, with tests. profiles (calm / normal / maniac),
  acceleration and braking, cornering speed from the curve radius, lights, junctions, roundabouts, rush hour traffic,
  overtaking, gps noise.
- `server/routing`: routes (graphhopper with a key, valhalla without), search (nominatim), traffic from tomtom,
  stations and signs from openstreetmap (overpass). everything cached in the db.
- `server/tiles`: a pmtiles reader, so the server can hand out the map as plain z/x/y tiles.
- `server/*.go`: pocketbase as the backend. collections, the `/api/hptm/*` api, dev panel, cache and gzip.
- `panel/`: the web panel (react + vite + maplibre). live phones, route from the map, stops, convoy, speed chart.
  texts are polish in the code, english lives in `panel/src/en.ts` (the build fails if something is missing).
- `deploy/deploy.sh`: pull, build, restart and check it came up. for docker compose.

## running it

```sh
cp .env.example .env      # at least set the admin password
docker compose up -d --build
```

the panel is at `http://localhost:8090`, log in with the admin account from `.env`. on first start the server
downloads the map of poland (~4.6 GB from [protomaps](https://protomaps.com) builds), so give it a minute.
after that it checks for a newer one every week.

### the map

in the panel: settings → **server map**. pick one:

- **no map**: nothing gets downloaded, panel and app use [carto](https://carto.com/basemaps) tiles (openstreetmap) from the internet
- **country**: any from the list, the panel shows roughly how big it'll be (poland ~4.6 GB, germany ~5 GB)
- **area**: your own box `minLon,minLat,maxLon,maxLat`

switching countries starts the download right away, the old map keeps working until the new one is complete.
turning it off deletes the file. the choice lives in `data/pb/map/config.json`, no need to touch `.env`
(`MAP_DISABLE=1` still means "no map" as the starting point).

locally without docker:

```sh
cd server && go run . serve --http 127.0.0.1:8090
cd panel && npm ci && npm run dev    # proxies /api and /map to PB_DEV_URL (localhost:8090 by default)
```

### putting it on the internet

by default the port only listens on `127.0.0.1`, so nothing gets in from outside until you put a reverse proxy
(caddy, nginx, whatever) next to it. the proxy sets `X-Real-IP`, and the server believes that header **only** from
addresses in `TRUSTED_PROXIES` (localhost and docker networks by default, since a proxy on the same host connects
from the docker gateway). the proxy **must** set `X-Real-IP`, otherwise everyone looks like that gateway. from anyone
else the address headers are dropped before pocketbase sees them, so nobody can claim `127.0.0.1` and skip the login
rate limit.

proxy on another machine: `BIND=0.0.0.0`, the firewall lets only the proxy in, and its address goes to `TRUSTED_PROXIES`.

the pocketbase admin panel (`/_/`) only lets in addresses from `ADMIN_NETS` (localhost and private networks by default;
networks you set replace the defaults, nothing is appended). the server runs as a regular user in the container.

### my phones and other people's

when pairing a phone in the panel you choose whether it's **yours** or **someone else's**. yours sees and changes
everything like the panel. someone else's only sees its own stuff: routes and profiles it saved, rides it computed
or recorded, and whatever the panel just told it to drive. there's a toggle next to every device too.

## keys (all optional)

| variable | what for | without it |
|---|---|---|
| `GRAPHHOPPER_KEY` | better routes | valhalla from openstreetmap.de, does the job too |
| `TOMTOM_KEY` | real traffic "right now" + a traffic layer on the map | rush hour model |
| `NTFY_URL` | push to your phone when a drive ends / blows up | only notifications in an open panel |
| `NTFY_LANG` | `pl` = polish notifications | english |

the rest is in `.env.example`. the server keeps an eye on tomtom's free limits itself, you can see them in the dev panel (`#dev`).

## driving profiles (km/h)

| road | calm | normal | maniac |
|---|---|---|---|
| city | 40-50 | 45-57 | 55-75 |
| residential | 20-30 | 25-35 | 30-45 |
| local | 60-80 | 70-90 | 90-120 |
| national | 80-90 | 85-100 | 110-140 |
| expressway | 105-120 | 115-135 | 170-200 |
| motorway | 115-135 | 135-155 | 200-250 |

calm and normal roughly follow the signs, maniac doesn't give a damn. every class can be overridden with sliders
and saved as your own profile.

## api

everything under `/api/hptm`, with an `Authorization: <token>` header (admin, or a phone token from pairing).
error messages are polish when `Accept-Language` starts with `pl`, english otherwise.

- `GET /profiles`: profiles, road classes and what the server can do (`features`)
- `GET /search?q=...`, `GET /reverse?lat=&lon=`: search and a name for a point from the map
- `POST /rides`: computes a drive
  `{points:[{name,lat,lon,stop_s?,kind?}], profile, classes?, loop?, round_trip?, departure?, signals?, green_wave?, seed?}`
  → `{id, name, summary, line, segments, speed, departure, live}`
  - `departure` (rfc 3339) sets how busy the roads are; for "right now" drives with a tomtom key real traffic is used
  - `signals: [{lat, lon, stop_s}]`: lights clicked on the map. `stop_s > 0` means always red for that many seconds, `0` always green
  - `green_wave`: after a green, the next lights are almost always green too
- `GET /rides/{id}`: the full ride (samples every 1 s) for the phone
- `POST /rides/recorded`: a real drive recorded on a phone → a regular ride to play back
- `GET /rides/{id}/fuel`, `GET /rides/{id}/poi`: fuel stations and signs along the route (lights, stop, crossings, rail crossings, speed cameras)
- `POST /pairing` (admin) → a code and a `hptm://pair?...` link for the qr, `POST /pair` → a phone token
- `POST /devices/{id}/command`: `{action: drive|pause|resume|rate|stop, ride?, rate?, from_s?}`, the phone listens via realtime
- `POST|DELETE /devices/{id}/schedule`: start at a set time, the server sends `drive` itself
- `GET /map/style/{dark,light}.json`, `GET /map/tiles/{version}/{z}/{x}/{y}.mvt`: the map, tiles cached for a year
  (with no map downloaded the style points at carto tiles)
- `GET /map`, `POST /map/config` (admin): map state and choice `{mode: off|country|bbox, country?, bbox?}`
- `GET /map/traffic/{z}/{x}/{y}`: tomtom traffic tiles through the server (the key never reaches the browser)
- `GET /dev` (admin): service call counters, limits, logs and other guts

pocketbase collections: `devices`, `pairings`, `routes`, `rides`, `presets`, `cache`, `stats`.

## tests

```sh
cd server && go test ./...
HPTM_LIVE=1 go test -v -run Live ./routing/    # against the real valhalla
```

## other people's data and licenses

map: © [openstreetmap](https://openstreetmap.org/copyright) (odbl), tiles from protomaps builds or © [carto](https://carto.com/attributions).
country borders: [sandstrom/country-bounding-boxes](https://github.com/sandstrom/country-bounding-boxes) (unlicense, natural earth).
traffic: © tomtom. panel fonts: barlow, barlow condensed, jetbrains mono (ofl).

## license

[AGPL-3.0-or-later](LICENSE). take it, change it, host it yourself. but if you let others use a modified server
(even just over the network, as a service), you give them its source too, under the same license. no locking it in a drawer.
