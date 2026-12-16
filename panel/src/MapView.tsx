import { useEffect, useRef, useState } from "react"
import * as maplibregl from "maplibre-gl"
import workerUrl from "maplibre-gl/dist/maplibre-gl-worker.mjs?worker&url"
import { pb, splitLine, type Device, type Place, type SignalRule, type Station } from "./api"
import { IconMoon, IconSigns, IconSun, IconTraffic } from "./icons"
import { POI_LABELS, signImage, type POI, type POIKind } from "./signs"

// MapLibre 6 szuka workera obok swojego pliku - po buildzie go tam nie ma, więc Vite pakuje go osobno i podajemy adres
maplibregl.setWorkerUrl(workerUrl)

// mapa: zwykłe kafelki z/x/y z naszego serwera (styl podaje adres z wersją mapy - przeglądarka trzyma je w cache)

export type Theme = "dark" | "light"
const styleUrl = (t: Theme) => `${window.location.origin}/map/style/${t}.json`
const cssVar = (n: string) => getComputedStyle(document.documentElement).getPropertyValue(n).trim()

type Line = [number, number][]
const empty = { type: "FeatureCollection" as const, features: [] }
const lineData = (l: Line | null) => ({
  type: "FeatureCollection" as const,
  features: l && l.length > 1 ? [{ type: "Feature" as const, properties: {}, geometry: { type: "LineString" as const, coordinates: l.map(([la, lo]) => [lo, la]) } }] : [],
})

export type MapPoint = { index: number; place: Place; label: string }

type Props = {
  /** linia trasy do pokazania (policzona albo ta, którą jedzie wybrany telefon) */
  line: Line | null
  /** wybrany telefon jedzie po `line` - część przejechana inaczej */
  tracking: Device | null
  devices: Device[]
  selected: string | null
  points: MapPoint[]
  pick: { lat: number; lon: number } | null
  onLongPress: (lat: number, lon: number) => void
  onMovePoint: (i: number, lat: number, lon: number) => void
  /** stacje paliw przy trasie - kliknięcie dodaje postój */
  stations: Station[]
  onStation: (s: Station) => void
  /** serwer ma klucz TomTom - można włączyć warstwę natężenia ruchu */
  traffic: boolean
  /** sygnalizacja, znaki, przejazdy przy trasie */
  poi: POI[]
  /** ustawienia z panelu (zapamiętane w przeglądarce) */
  theme: Theme
  setTheme: (t: Theme) => void
  showTraffic: boolean
  setShowTraffic: (b: boolean) => void
  showPoi: boolean
  setShowPoi: (b: boolean) => void
  /** akcent (kolor trasy) - zmiana przemalowuje warstwy */
  accent: string
  /** światła ustawione ręcznie (czerwone / zielone) i co zrobić po kliknięciu w sygnalizację */
  signalRules: SignalRule[]
  onSignal: (lat: number, lon: number, stopS: number | null) => void
  /** wygląd telefonu na mapie i grubość trasy */
  marker: MarkerStyle
  thick: boolean
}

export type MarkerStyle = "arrow" | "car" | "dot"

/** mapa (MapLibre, kafelki z własnego serwera): trasa, punkty, telefony ze strzałką kierunku. */
export function MapView({ line, tracking, devices, selected, points, pick, onLongPress, onMovePoint, stations, onStation, traffic, poi, theme, setTheme, showTraffic, setShowTraffic, showPoi, setShowPoi, accent, signalRules, onSignal, marker, thick }: Props) {
  const div = useRef<HTMLDivElement>(null)
  const map = useRef<maplibregl.Map | null>(null)
  const markers = useRef(new Map<string, maplibregl.Marker>())
  const pointMarkers = useRef<maplibregl.Marker[]>([])
  const pickMarker = useRef<maplibregl.Marker | null>(null)
  const [styleLoads, setStyleLoads] = useState(0) // licznik wczytań stylu - po zmianie motywu trzeba dodać warstwy od nowa
  const handlers = useRef({ onLongPress, onMovePoint, onStation, onSignal })
  useEffect(() => { handlers.current = { onLongPress, onMovePoint, onStation, onSignal } })
  const stationMarkers = useRef<maplibregl.Marker[]>([])

  useEffect(() => {
    const m = new maplibregl.Map({
      container: div.current!, style: styleUrl(theme), center: [19.4, 52.1], zoom: 5.6, attributionControl: { compact: true },
      // kafelki ruchu idą przez nasz serwer i wymagają zalogowania
      transformRequest: (url) => (url.includes("/map/traffic/") ? { url, headers: { Authorization: pb.authStore.token } } : undefined),
    })
    m.addControl(new maplibregl.NavigationControl({ visualizePitch: true }), "top-right")
    m.on("styleimagemissing", (e) => { if (e.id in POI_LABELS) m.addImage(e.id, signImage(e.id as POIKind), { pixelRatio: 2 }) })
    // stuknięcie w znak → co to i na którym kilometrze
    m.on("click", "poi", (e) => {
      const f = e.features?.[0]
      if (!f) return
      const pr = f.properties as { kind: POIKind; km: number; maxspeed?: string }
      const [lon, lat] = (f.geometry as { coordinates: number[] }).coordinates
      const el = document.createElement("div")
      el.innerHTML = `<b>${POI_LABELS[pr.kind]}</b><br><span class="mono">km ${pr.km}${pr.maxspeed ? ` · ${esc(String(pr.maxspeed))} km/h` : ""}</span>`
      const popup = new maplibregl.Popup({ closeButton: false, offset: 14 }).setLngLat([lon, lat])
      if (pr.kind === "signal") {
        // światła z mapy: na tym skrzyżowaniu zawsze czerwone / zawsze zielone / jak wyjdzie
        const row = document.createElement("div")
        row.className = "popup-buttons"
        for (const [label, v] of [["czerwone 30 s", 30], ["60 s", 60], ["90 s", 90], ["zielone", 0], ["losowo", null]] as const) {
          const b = document.createElement("button")
          b.className = "small"
          b.textContent = label
          b.onclick = () => { handlers.current.onSignal(lat, lon, v); popup.remove() }
          row.appendChild(b)
        }
        el.appendChild(row)
      }
      popup.setDOMContent(el).addTo(m)
    })
    m.on("mouseenter", "poi", () => { m.getCanvas().style.cursor = "pointer" })
    m.on("mouseleave", "poi", () => { m.getCanvas().style.cursor = "" })
    m.on("style.load", () => setStyleLoads((x) => x + 1))

    // przytrzymanie palca (telefon) albo prawy klik (komputer) → menu punktu
    let timer = 0
    let last = 0
    const fire = (ll: maplibregl.LngLat) => {
      if (Date.now() - last < 800) return // Chrome na Androidzie daje i nasz timer, i contextmenu
      last = Date.now()
      handlers.current.onLongPress(ll.lat, ll.lng)
    }
    const cancel = () => clearTimeout(timer)
    m.on("touchstart", (e) => {
      cancel()
      if (e.originalEvent.touches.length !== 1) return
      timer = window.setTimeout(() => fire(e.lngLat), 550)
    })
    m.on("touchend", cancel)
    m.on("touchcancel", cancel)
    m.on("touchmove", cancel)
    m.on("movestart", cancel)
    m.on("contextmenu", (e) => { e.preventDefault(); fire(e.lngLat) })

    map.current = m
    return () => { cancel(); m.remove(); map.current = null }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  const firstTheme = useRef(theme)
  useEffect(() => {
    if (firstTheme.current === theme) return
    firstTheme.current = theme
    map.current?.setStyle(styleUrl(theme))
  }, [theme])

  // warstwy trasy: obwódka, część do przejechania, część przejechana
  useEffect(() => {
    const m = map.current
    if (!m || !styleLoads || m.getSource("route")) return
    const round = { "line-join": "round" as const, "line-cap": "round" as const }
    m.addSource("route", { type: "geojson", data: empty })
    m.addSource("route-done", { type: "geojson", data: empty })
    m.addSource("poi", { type: "geojson", data: empty })
    m.addSource("rules", { type: "geojson", data: empty })
    const w = ["interpolate", ["linear"], ["zoom"], 6, 3, 12, 5, 16, 8] as maplibregl.ExpressionSpecification
    const wc = ["interpolate", ["linear"], ["zoom"], 6, 6, 12, 9, 16, 13] as maplibregl.ExpressionSpecification
    m.addLayer({ id: "route-casing", type: "line", source: "route", paint: { "line-color": "#000", "line-width": wc, "line-opacity": 0.55 }, layout: round })
    m.addLayer({ id: "route", type: "line", source: "route", paint: { "line-color": cssVar("--accent"), "line-width": w }, layout: round })
    m.addLayer({ id: "route-done", type: "line", source: "route-done", paint: { "line-color": cssVar("--done"), "line-width": w, "line-dasharray": [1, 1.6] }, layout: { "line-join": "round" } })
    // światła ustawione ręcznie: kolorowy pierścień pod znakiem
    m.addLayer({
      id: "rules", type: "circle", source: "rules", minzoom: 9,
      paint: { "circle-radius": ["interpolate", ["linear"], ["zoom"], 9, 7, 15, 15], "circle-color": "transparent", "circle-stroke-width": 3, "circle-stroke-color": ["case", [">", ["get", "stop_s"], 0], "#ff4b3a", "#58d36a"] },
    })
    // znaki: od zoomu 10, bliżej większe; przy dużym zagęszczeniu część się chowa (bez nakładania)
    m.addLayer({
      id: "poi", type: "symbol", source: "poi", minzoom: 10,
      layout: {
        "icon-image": ["get", "kind"],
        "icon-size": ["interpolate", ["linear"], ["zoom"], 10, 0.6, 14, 0.9, 17, 1.15],
        "icon-allow-overlap": ["step", ["zoom"], false, 14, true],
        "symbol-sort-key": ["match", ["get", "kind"], "signal", 0, "rail", 1, "camera", 2, "stop", 3, "give_way", 4, 5],
      },
    })
  }, [styleLoads])

  // kolor trasy z akcentu, grubość z ustawień
  useEffect(() => {
    const m = map.current
    if (!m?.getLayer("route")) return
    m.setPaintProperty("route", "line-color", accent)
    const k = thick ? 1.6 : 1
    const w = ["interpolate", ["linear"], ["zoom"], 6, 3 * k, 12, 5 * k, 16, 8 * k] as maplibregl.ExpressionSpecification
    const wc = ["interpolate", ["linear"], ["zoom"], 6, 6 * k, 12, 9 * k, 16, 13 * k] as maplibregl.ExpressionSpecification
    m.setPaintProperty("route", "line-width", w)
    m.setPaintProperty("route-done", "line-width", w)
    m.setPaintProperty("route-casing", "line-width", wc)
  }, [accent, thick, styleLoads])

  useEffect(() => {
    const src = map.current?.getSource("rules") as maplibregl.GeoJSONSource | undefined
    src?.setData({ type: "FeatureCollection", features: signalRules.map((r) => ({ type: "Feature" as const, properties: { stop_s: r.stop_s }, geometry: { type: "Point" as const, coordinates: [r.lon, r.lat] } })) })
  }, [signalRules, styleLoads])

  // znaki przy trasie
  useEffect(() => {
    const m = map.current
    const src = m?.getSource("poi") as maplibregl.GeoJSONSource | undefined
    if (!src) return
    src.setData({
      type: "FeatureCollection",
      features: showPoi ? poi.map((p) => ({ type: "Feature" as const, properties: { kind: p.kind, km: p.km, maxspeed: p.maxspeed ?? "" }, geometry: { type: "Point" as const, coordinates: [p.lon, p.lat] } })) : [],
    })
  }, [poi, showPoi, styleLoads])

  // pierwszy błąd kafelka ruchu wyłącza warstwę do kliknięcia w przycisk - bez tego każde ruszenie mapą
  // to kolejna seria zapytań w TomToma (i w limit)
  const [trafficError, setTrafficError] = useState("")
  useEffect(() => {
    const m = map.current
    if (!m) return
    const onError = (ev: maplibregl.ErrorEvent & { sourceId?: string }) => {
      if (ev.sourceId !== "traffic") return
      const status = (ev.error as { status?: number } | undefined)?.status
      setTrafficError(status ? `HTTP ${status}` : ev.error?.message || "błąd")
    }
    m.on("error", onError)
    return () => { m.off("error", onError) }
  }, [styleLoads])

  // natężenie ruchu (TomTom, jak w Mapach Google) - pod trasą, odświeżane co 2 minuty
  useEffect(() => {
    const m = map.current
    if (!m || !styleLoads) return
    const on = traffic && showTraffic && !trafficError
    const tiles = () => [`${window.location.origin}/map/traffic/{z}/{x}/{y}?dark=${theme === "dark" ? 1 : 0}&t=${Math.floor(Date.now() / 120000)}`]
    if (!on) {
      if (m.getLayer("traffic")) m.removeLayer("traffic")
      if (m.getSource("traffic")) m.removeSource("traffic")
      return
    }
    if (!m.getSource("traffic")) {
      m.addSource("traffic", { type: "raster", tiles: tiles(), tileSize: 256, minzoom: 5, maxzoom: 18, attribution: "ruch © TomTom" })
      m.addLayer({ id: "traffic", type: "raster", source: "traffic", paint: { "raster-opacity": 0.9 } }, "route-casing")
    }
    const timer = setInterval(() => (m.getSource("traffic") as maplibregl.RasterTileSource | undefined)?.setTiles(tiles()), 120000)
    return () => clearInterval(timer)
  }, [traffic, showTraffic, styleLoads, theme, trafficError])

  // dopasowanie widoku tylko przy nowej linii (nie przy każdym ruchu telefonu)
  useEffect(() => {
    const m = map.current
    if (!m || !line || line.length < 2) return
    const b = new maplibregl.LngLatBounds()
    line.forEach(([la, lo]) => b.extend([lo, la]))
    m.fitBounds(b, { padding: 50, duration: 600 })
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [line])

  // linia + ślad: przejechana część niebieska, reszta pomarańczowa
  useEffect(() => {
    const m = map.current
    if (!m || !styleLoads) return
    const route = m.getSource("route") as maplibregl.GeoJSONSource | undefined
    const done = m.getSource("route-done") as maplibregl.GeoJSONSource | undefined
    if (!route || !done) return
    const p = tracking?.position
    if (line && p?.lat) {
      const sp = splitLine(line, [p.lat, p.lon], p.progress)
      route.setData(lineData(sp.rest))
      done.setData(lineData(sp.done))
    } else {
      route.setData(lineData(line))
      done.setData(empty)
    }
  }, [line, tracking, styleLoads])

  // punkty trasy (A, 1, 2..., B) - można je przeciągać
  useEffect(() => {
    const m = map.current
    if (!m) return
    pointMarkers.current.forEach((x) => x.remove())
    pointMarkers.current = points.map((p) => {
      const el = document.createElement("div")
      el.className = "pin"
      el.textContent = p.label
      const mk = new maplibregl.Marker({ element: el, draggable: true, anchor: "bottom" }).setLngLat([p.place.lon, p.place.lat]).addTo(m)
      mk.on("dragend", () => { const ll = mk.getLngLat(); handlers.current.onMovePoint(p.index, ll.lat, ll.lng) })
      return mk
    })
  }, [points])

  // stacje paliw (z „⛽ stacje”) - stuknięcie dodaje postój 10 min
  useEffect(() => {
    const m = map.current
    stationMarkers.current.forEach((x) => x.remove())
    if (!m) return
    stationMarkers.current = stations.map((st) => {
      const el = document.createElement("button")
      el.className = "fuel"
      el.innerHTML = FUEL_SVG
      el.title = `${st.name} · km ${st.km} – dodaj postój`
      el.onclick = (e) => { e.stopPropagation(); if (confirm(`postój 10 min: ${st.name} (km ${st.km})?`)) handlers.current.onStation(st) }
      return new maplibregl.Marker({ element: el, anchor: "center" }).setLngLat([st.lon, st.lat]).addTo(m)
    })
  }, [stations])

  // zaznaczone miejsce z przytrzymania
  useEffect(() => {
    const m = map.current
    pickMarker.current?.remove()
    pickMarker.current = null
    if (!m || !pick) return
    const el = document.createElement("div")
    el.className = "pin pick"
    el.textContent = "?"
    pickMarker.current = new maplibregl.Marker({ element: el, anchor: "bottom" }).setLngLat([pick.lon, pick.lat]).addTo(m)
  }, [pick])

  // telefony
  useEffect(() => {
    const m = map.current
    if (!m) return
    const present = new Set<string>()
    for (const d of devices) {
      const p = d.position
      if (!p || !p.lat) continue
      present.add(d.id)
      let mk = markers.current.get(d.id)
      if (!mk) {
        const el = document.createElement("div")
        mk = new maplibregl.Marker({ element: el, anchor: "center" }).setLngLat([p.lon, p.lat]).addTo(m)
        markers.current.set(d.id, mk)
      }
      mk.setLngLat([p.lon, p.lat])
      const el = mk.getElement()
      el.className = "marker" + (d.id === selected ? " selected" : "")
      const col = d.id === selected ? cssVar("--accent") : "#ece7d8"
      el.innerHTML = `<svg width="28" height="28" viewBox="0 0 28 28" style="transform:rotate(${marker === "dot" ? 0 : p.heading || 0}deg)">${MARKERS[marker](col)}</svg><span>${esc(d.name)} · ${Math.round((p.v || 0) * 3.6)} km/h</span>`
    }
    for (const [id, mk] of markers.current) if (!present.has(id)) { mk.remove(); markers.current.delete(id) }
  }, [devices, selected, accent, marker])

  // bez linii mapa jedzie za wybranym telefonem
  useEffect(() => {
    const d = devices.find((x) => x.id === selected)
    if (d?.position?.lat && !line && map.current) map.current.easeTo({ center: [d.position.lon, d.position.lat], duration: 800 })
  }, [devices, selected, line])

  return (
    <>
      <div ref={div} className="map" />
      <div className="map-buttons">
        <button title={theme === "dark" ? "jasna mapa" : "ciemna mapa"} onClick={() => setTheme(theme === "dark" ? "light" : "dark")}>{theme === "dark" ? <IconSun /> : <IconMoon />}</button>
        {traffic && (trafficError
          ? <button title={`korki nie działają (${trafficError}) - kliknij, żeby spróbować jeszcze raz`} className="broken" onClick={() => { setTrafficError(""); setShowTraffic(true) }}><IconTraffic /></button>
          : <button title="natężenie ruchu" className={showTraffic ? "active" : ""} onClick={() => setShowTraffic(!showTraffic)}><IconTraffic /></button>)}
        <button title="sygnalizacja i znaki przy trasie" className={showPoi ? "active" : ""} onClick={() => setShowPoi(!showPoi)}><IconSigns /></button>
      </div>
    </>
  )
}

// telefon na mapie: strzałka, autko z góry albo kropka
const MARKERS: Record<MarkerStyle, (col: string) => string> = {
  arrow: (c) => `<path d="M14 2 L24 25 L14 19.5 L4 25 Z" fill="${c}" stroke="#0e0f0c" stroke-width="2" stroke-linejoin="round"/>`,
  car: (c) => `<rect x="8" y="3" width="12" height="22" rx="4" fill="${c}" stroke="#0e0f0c" stroke-width="2"/><rect x="10" y="7" width="8" height="5" rx="1.5" fill="#0e0f0c" opacity=".75"/><rect x="10" y="17" width="8" height="4" rx="1.5" fill="#0e0f0c" opacity=".5"/>`,
  dot: (c) => `<circle cx="14" cy="14" r="8" fill="${c}" stroke="#0e0f0c" stroke-width="3"/>`,
}

const FUEL_SVG = `<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" style="display:block;margin:auto"><path d="M4 21V5a2 2 0 0 1 2-2h6a2 2 0 0 1 2 2v16M3 21h12M4 10h10M14 8l3 2v7a1.5 1.5 0 0 0 3 0V8l-3-3"/></svg>`

function esc(s: string) {
  return s.replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c]!)
}
