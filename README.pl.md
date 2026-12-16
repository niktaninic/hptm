# hptm, serwer

[english](README.md) · **polski**

**hptm** (high speed traveling mock) to fake gps na androida, tylko że zamiast teleportować telefon w jeden punkt,
naprawdę *jedzie* po trasie. hamuje przed zakrętem, stoi na czerwonym, wyprzedza, wlecze się w korku o 16:30.
apka jest w osobnym repo: [niktaninic/hptm-android](https://github.com/niktaninic/hptm-android) (gotowe apk w [wydaniach](https://github.com/niktaninic/hptm-android/releases)).

ten serwer robi całą brudną robotę. szuka miejsc, liczy trasę i symuluje przejazd sekunda po sekundzie.
telefon dostaje gotową listę próbek i tylko ją odtwarza jako lokalizację. przy okazji jest panel www
do sterowania telefonami z kompa i sam serwuje mapę (polska, dowolny kraj albo żadna), więc nic nie zależy od google.
panel i apka gadają po polsku i po angielsku.

![panel: telefon jedzie Warszawa → Łódź](docs/panel-drive-pl.gif)

<img src="docs/panel-phone-pl.png" width="300" alt="panel na telefonie"> <img src="docs/map-settings-pl.png" width="380" alt="ustawienia mapy">

> ⚠️ do testowania własnych apek, zabawy i nauki. nie do oszukiwania ludzi, pracodawców ani apek, których regulaminy
> zabraniają fake gps. na lokalizacji z hptm i tak jest flaga „mock”, nie ukrywamy jej.

## co tu jest

- `server/engine`: symulacja jazdy. czyste go, bez zależności, z testami. profile (spokojny / normalny / wariat),
  przyspieszanie i hamowanie, prędkość w zakrętach z promienia, światła, skrzyżowania, ronda, korki wg godzin
  szczytu, wyprzedzanie, szum gps.
- `server/routing`: trasy (graphhopper z kluczem, valhalla bez), wyszukiwarka (nominatim), ruch z tomtom,
  stacje i znaki z openstreetmap (overpass). wszystko z cache w bazie.
- `server/tiles`: czytnik plików pmtiles, żeby serwer oddawał mapę zwykłymi kafelkami z/x/y.
- `server/*.go`: pocketbase jako backend. kolekcje, api `/api/hptm/*`, panel deweloperski, cache i gzip.
- `panel/`: panel www (react + vite + maplibre). telefony na żywo, trasa z mapy, postoje, konwój, wykres prędkości.
  teksty po polsku w kodzie, angielskie w `panel/src/en.ts` (build pada, jak czegoś brakuje).
- `deploy/deploy.sh`: pull, build, restart i sprawdzenie, czy wstało. pod docker compose.

## odpalenie

```sh
cp .env.example .env      # uzupełnij przynajmniej hasło admina
docker compose up -d --build
```

panel jest na `http://localhost:8090`, logujesz się kontem admina z `.env`. przy pierwszym starcie serwer ściąga
mapę polski (~4,6 GB z buildów [protomaps](https://protomaps.com)), więc chwilę mu zejdzie. potem co tydzień
sprawdza, czy jest nowsza.

### mapa

w panelu: ustawienia → **mapa serwera**. do wyboru:

- **bez mapy**: nic się nie ściąga, panel i apka biorą kafelki [carto](https://carto.com/basemaps) (openstreetmap) z internetu
- **kraj**: dowolny z listy, panel pokazuje, ile mniej więcej zajmie (polska ~4,6 GB, niemcy ~5 GB)
- **obszar**: własny prostokąt `minLon,minLat,maxLon,maxLat`

zmiana kraju zaczyna pobieranie od razu, stara mapa działa, dopóki nowa się nie ściągnie. wyłączenie kasuje plik.
ustawienie siedzi w `data/pb/map/config.json`, `.env` nie trzeba ruszać (`MAP_DISABLE=1` to dalej „bez mapy” na start).

lokalnie bez dockera:

```sh
cd server && go run . serve --http 127.0.0.1:8090
cd panel && npm ci && npm run dev    # proxy /api i /map na PB_DEV_URL (domyślnie localhost:8090)
```

### wystawienie na świat

domyślnie port słucha tylko na `127.0.0.1`, więc z zewnątrz nic nie wejdzie, dopóki nie postawisz reverse proxy
(caddy, nginx, cokolwiek) obok. proxy ustawia `X-Real-IP`, a serwer wierzy temu nagłówkowi **tylko** od adresów
z `TRUSTED_PROXIES` (domyślnie localhost i sieci dockera, bo proxy na tym samym hoście łączy się z bramki dockera).
proxy **musi** ustawiać `X-Real-IP`, inaczej wszyscy wyglądają jak ta bramka. od kogokolwiek innego nagłówki z adresem wylatują, zanim zobaczy je
pocketbase, więc nikt nie wpisze sobie `127.0.0.1` i nie ominie limitu prób logowania.

proxy na innej maszynie: `BIND=0.0.0.0`, firewall wpuszcza na port tylko proxy, a jego adres idzie do `TRUSTED_PROXIES`.

panel admina pocketbase (`/_/`) wpuszcza tylko adresy z `ADMIN_NETS` (domyślnie localhost i sieci prywatne,
ustawione sieci zastępują domyślne, nic nie jest doklejane). serwer w kontenerze chodzi jako zwykły użytkownik.

### moje i cudze telefony

parując telefon w panelu wybierasz, czy to **twój** telefon, czy **cudzy**. twój widzi i zmienia wszystko jak panel.
cudzy widzi tylko swoje: trasy i profile, które sam zapisał, przebiegi, które sam policzył albo nagrał, i to,
co panel kazał mu właśnie jechać. przełącznik jest też przy każdym urządzeniu w panelu.

## klucze (wszystkie opcjonalne)

| zmienna | po co | bez niej |
|---|---|---|
| `GRAPHHOPPER_KEY` | lepsze trasy | valhalla z openstreetmap.de, też daje radę |
| `TOMTOM_KEY` | prawdziwy ruch „teraz” + warstwa korków na mapie | model godzin szczytu |
| `NTFY_URL` | push na telefon, jak jazda się skończy / wywali | tylko powiadomienia w otwartym panelu |
| `NTFY_LANG` | `pl` = powiadomienia po polsku | po angielsku |

reszta jest w `.env.example`. darmowe limity tomtom serwer pilnuje sam, widać je w panelu dev (`#dev`).

## profile jazdy (km/h)

| droga | spokojny | normalny | wariat |
|---|---|---|---|
| miasto | 40-50 | 45-57 | 55-75 |
| osiedle | 20-30 | 25-35 | 30-45 |
| lokalna | 60-80 | 70-90 | 90-120 |
| krajowa | 80-90 | 85-100 | 110-140 |
| ekspresowa | 105-120 | 115-135 | 170-200 |
| autostrada | 115-135 | 135-155 | 200-250 |

spokojny i normalny jadą mniej więcej wg znaków, wariat ma je w dupie. każdą klasę da się nadpisać suwakami
i zapisać jako własny profil.

## api

wszystko pod `/api/hptm`, z nagłówkiem `Authorization: <token>` (admin albo token telefonu z parowania).
komunikaty błędów są po polsku, jak `Accept-Language` zaczyna się od `pl`, inaczej po angielsku.

- `GET /profiles`: profile, klasy dróg i co serwer umie (`features`)
- `GET /search?q=...`, `GET /reverse?lat=&lon=`: wyszukiwarka i nazwa punktu z mapy
- `POST /rides`: liczy przejazd
  `{points:[{name,lat,lon,stop_s?,kind?}], profile, classes?, loop?, round_trip?, departure?, signals?, green_wave?, seed?}`
  → `{id, name, summary, line, segments, speed, departure, live}`
  - `departure` (rfc 3339) ustawia tłok na drogach, dla jazdy „teraz” z kluczem tomtom brany jest prawdziwy ruch
  - `signals: [{lat, lon, stop_s}]`: światła kliknięte na mapie. `stop_s > 0` to zawsze czerwone tyle sekund, `0` to zawsze zielone
  - `green_wave`: po zielonym kolejne światła prawie zawsze też zielone
- `GET /rides/{id}`: pełny przebieg (próbki co 1 s) dla telefonu
- `POST /rides/recorded`: nagrana prawdziwa jazda z telefonu → zwykły przebieg do odtworzenia
- `GET /rides/{id}/fuel`, `GET /rides/{id}/poi`: stacje paliw i znaki przy trasie (światła, stop, przejścia, przejazdy, fotoradary)
- `POST /pairing` (admin) → kod i link `hptm://pair?...` do qr, `POST /pair` → token telefonu
- `POST /devices/{id}/command`: `{action: drive|pause|resume|rate|stop, ride?, rate?, from_s?}`, telefon słucha przez realtime
- `POST|DELETE /devices/{id}/schedule`: start o godzinie, serwer sam wyśle `drive`
- `GET /map/style/{dark,light}.json`, `GET /map/tiles/{wersja}/{z}/{x}/{y}.mvt`: mapa, kafelki z cache na rok
  (bez pobranej mapy styl wskazuje kafelki carto)
- `GET /map`, `POST /map/config` (admin): stan mapy i wybór `{mode: off|country|bbox, country?, bbox?}`
- `GET /map/traffic/{z}/{x}/{y}`: kafelki korków tomtom przez serwer (klucz nie wychodzi do przeglądarki)
- `GET /dev` (admin): liczniki wywołań usług, limity, logi i inne bebechy

kolekcje pocketbase: `devices`, `pairings`, `routes`, `rides`, `presets`, `cache`, `stats`.

## testy

```sh
cd server && go test ./...
HPTM_LIVE=1 go test -v -run Live ./routing/    # z prawdziwą valhallą
```

## cudze dane i licencje

mapa: © [openstreetmap](https://openstreetmap.org/copyright) (odbl), kafelki z buildów protomaps albo © [carto](https://carto.com/attributions).
granice krajów: [sandstrom/country-bounding-boxes](https://github.com/sandstrom/country-bounding-boxes) (unlicense, natural earth).
korki: © tomtom. czcionki w panelu: barlow, barlow condensed, jetbrains mono (ofl).

## licencja

[AGPL-3.0-or-later](LICENSE). bierz, zmieniaj, stawiaj u siebie. ale jak udostępniasz zmieniony serwer innym
(też tylko przez sieć, jako usługę), to dajesz im też jego kod na tej samej licencji. bez zamykania w szufladzie.
