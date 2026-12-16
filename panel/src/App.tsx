import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react"
import QRCode from "qrcode"
import {
  pb, search, reverse, fetchStations, fetchPOI, fetchRecorded, fetchPresets, along, STOP_ICONS, schedule, cancelSchedule, trafficLabel, when, fetchProfiles, fetchRideInfo, computeRide, createPairing, sendCommand, km, duration, ago, clock, splitLine,
  PROFILE_LABELS, CLASS_LABELS, STATE_LABELS,
  type Command, type Place, type SignalRule, type Preset, type Recorded, type RideInfo, type Station, type Profiles, type Device, type RideResult, type SpeedRange, type SavedRoute,
} from "./api"
import { MapView, type MapPoint, type MarkerStyle, type Theme } from "./MapView"
import { SpeedChart } from "./SpeedChart"
import { POI_LABELS, POI_ORDER, signURL, type POI, type POIKind } from "./signs"
import {
  IconArrow, IconClock, IconCode, IconCoffee, IconFuel, IconOut, IconPause, IconPhone, IconPlay, IconPlus, IconSave, IconSettings, IconStop, IconSwap, IconTrash, IconX,
} from "./icons"
import { lang, locale, setLang, t } from "./i18n"
import { MapSettings } from "./MapSettings"

// dev panel as a separate chunk - opening the normal panel doesn't download it
const Dev = lazy(() => import("./Dev").then((m) => ({ default: m.Dev })))

export default function App() {
  const [loggedIn, setLoggedIn] = useState(pb.authStore.isSuperuser)
  useEffect(() => pb.authStore.onChange(() => setLoggedIn(pb.authStore.isSuperuser)), [])
  const [view, setView] = useState(() => (location.hash === "#dev" ? "dev" : "main"))
  useEffect(() => { const f = () => setView(location.hash === "#dev" ? "dev" : "main"); addEventListener("hashchange", f); return () => removeEventListener("hashchange", f) }, [])
  if (!loggedIn) return <Login />
  return view === "dev" ? <Suspense fallback={null}><Dev onBack={() => { location.hash = "" }} /></Suspense> : <Panel />
}

function Login() {
  const [email, setEmail] = useState("")
  const [password, setPassword] = useState("")
  const [error, setError] = useState("")
  return (
    <form className="login" onSubmit={async (e) => {
      e.preventDefault()
      setError("")
      try { await pb.collection("_superusers").authWithPassword(email, password) } catch { setError(t("zły login albo hasło")) }
    }}>
      <Brand />
      <input placeholder="e-mail" value={email} onChange={(e) => setEmail(e.target.value)} autoComplete="username" />
      <input placeholder={t("hasło")} type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="current-password" />
      <button className="primary block">{t("zaloguj")} <IconArrow /></button>
      {error && <p className="error">{error}</p>}
    </form>
  )
}

type PointField = { text: string; place: Place | null; suggestions: Place[] }
const newField = (p: Place | null = null): PointField => ({ text: p?.name ?? "", place: p, suggestions: [] })

function Panel() {
  const [devices, setDevices] = useState<Device[]>([])
  const [selected, setSelected] = useState<string | null>(null)
  const [profiles, setProfiles] = useState<Profiles | null>(null)
  const [points, setPoints] = useState<PointField[]>([newField(), newField()])
  const [profile, setProfile] = useState("normal")
  const [classes, setClasses] = useState<Record<string, SpeedRange>>({})
  const [loop, setLoop] = useState(false)
  const [roundTrip, setRoundTrip] = useState(false)
  const [result, setResult] = useState<RideResult | null>(null)
  const [saved, setSaved] = useState<SavedRoute[]>([])
  const [notice, setNotice] = useState("")
  const [busy, setBusy] = useState(false)
  const [qr, setQr] = useState<{ ask: true } | { image: string; code: string; expires: string; trusted: boolean } | null>(null)
  const [slidersOpen, setSlidersOpen] = useState(false)
  const [pick, setPick] = useState<{ lat: number; lon: number; place: Place | null } | null>(null)
  const [rides, setRides] = useState<Record<string, RideInfo>>({}) // rides the phones are driving (line + summary)
  const [sheet, setSheet] = useState<Sheet>("half")
  const [startAt, setStartAt] = useState("") // datetime-local; empty = now
  const [stations, setStations] = useState<Station[] | null>(null) // fuel stations along the computed route
  const [poi, setPoi] = useState<Record<string, { poi: POI[]; counts: Record<string, number> }>>({}) // signs along rides
  const [settingsOpen, setSettingsOpen] = useState(false)
  const prefs = usePrefs()
  const [signalRules, setSignalRules] = useState<SignalRule[]>([]) // lights clicked on the map
  const [greenWave, setGreenWave] = useState(false)
  const [presets, setPresets] = useState<Preset[]>([])
  const [preset, setPreset] = useState<string | null>(null) // chosen custom profile
  const [recorded, setRecorded] = useState<Recorded[]>([])
  const [convoy, setConvoy] = useState<{ ids: string[]; gap: number } | null>(null)
  const notifyRef = useRef(prefs.notify)
  notifyRef.current = prefs.notify

  const safely = useCallback(async (f: () => Promise<void>) => {
    setBusy(true)
    try { await f() } catch (e: unknown) {
      const err = e as { response?: { message?: string }; message?: string }
      setNotice(err.response?.message || err.message || String(e))
    } finally { setBusy(false) }
  }, [])

  const loadSaved = useCallback(() => pb.collection("routes").getFullList<SavedRoute>({ sort: "-updated" }).then(setSaved), [])

  // live devices (PocketBase realtime)
  useEffect(() => {
    let alive = true
    pb.collection("devices").getFullList<Device>({ sort: "-last_seen" }).then((l) => alive && setDevices(l))
    const unsub = pb.collection("devices").subscribe<Device>("*", (e) => {
      setDevices((l) => {
        const old = l.find((x) => x.id === e.record.id)
        if (old && notifyRef.current) notifyState(old, e.record)
        if (e.action === "delete") return l.filter((x) => x.id !== e.record.id)
        const i = l.findIndex((x) => x.id === e.record.id)
        if (i < 0) return [e.record, ...l]
        const n = [...l]; n[i] = e.record; return n
      })
    })
    fetchProfiles().then(setProfiles)
    loadSaved()
    fetchPresets().then(setPresets).catch(() => {})
    fetchRecorded().then(setRecorded).catch(() => {})
    // refresh "seen ... ago" every 30 s
    const timer = setInterval(() => setDevices((l) => [...l]), 30000)
    return () => { alive = false; clearInterval(timer); unsub.then((f) => f()) }
  }, [loadSaved])

  useEffect(() => { if (!selected && devices.length) setSelected(devices[0].id) }, [devices, selected])

  // line and summary of the ride a phone is driving (for the trail and "left")
  const rideIds = devices.flatMap((d) => [d.ride, d.scheduled?.ride ?? ""]).filter(Boolean).join(",")
  useEffect(() => {
    for (const id of rideIds.split(",")) {
      if (!id || rides[id]) continue
      fetchRideInfo(id).then((r) => setRides((m) => ({ ...m, [id]: r }))).catch(() => {})
    }
  }, [rideIds, rides])

  // signs along the route: for the computed result or the ride the selected phone is driving
  const poiRide = (() => {
    const d = devices.find((x) => x.id === selected)
    return result?.id ?? (d && (d.state === "driving" || d.state === "paused") ? d.ride : "") ?? ""
  })()
  useEffect(() => {
    if (!poiRide || poi[poiRide] || !profiles?.features?.poi) return
    setPoi((m) => ({ ...m, [poiRide]: { poi: [], counts: {} } })) // one request per ride
    fetchPOI(poiRide).then((r) => setPoi((m) => ({ ...m, [poiRide]: { poi: r.poi ?? [], counts: r.counts ?? {} } }))).catch(() => {})
  }, [poiRide, poi, profiles])

  const updateField = (i: number, p: Partial<PointField>) => { setPoints((l) => l.map((x, j) => (j === i ? { ...x, ...p } : x))); setResult(null) }
  const request = (list = points) => {
    const pl = list.map((p) => p.place)
    if (pl.some((x) => !x)) { setNotice(t("wybierz miejsce dla każdego punktu (enter → z listy)")); return null }
    const departure = startAt ? new Date(startAt).toISOString() : undefined
    return {
      points: pl as Place[], profile, classes: Object.keys(classes).length ? classes : undefined, loop, round_trip: roundTrip, departure,
      signals: signalRules.length ? signalRules : undefined, green_wave: greenWave || undefined,
    }
  }
  const base = profiles?.profiles[profile]?.classes ?? {}
  const dev = devices.find((x) => x.id === selected)
  const compute = (list = points) => {
    const r = request(list)
    if (r) safely(async () => {
      setResult(await computeRide(r)); setSheet("half")
      setTimeout(() => document.querySelector(".result")?.scrollIntoView({ block: "nearest", behavior: "smooth" }), 300)
    })
  }
  /** new via point in its place along the computed route (no route yet - before the destination). */
  const withVia = (list: PointField[], place: Place) => {
    const f = newField(place)
    const vias = list.slice(1, -1).filter((x) => x.place)
    const line = result?.line
    if (!line) return [list[0], ...vias, f, list[list.length - 1]]
    const sorted = [...vias, f].sort((a, b) => along(line, a.place!) - along(line, b.place!))
    return [list[0], ...sorted, list[list.length - 1]]
  }
  /** stop at a station: add it and recompute right away. */
  const addStation = (st: Station, minutes = 10, kind = "fuel") => {
    const next = withVia(points, { name: `${STOP_ICONS[kind]} ${st.name}`, description: `km ${st.km}`, lat: st.lat, lon: st.lon, stop_s: minutes * 60, kind })
    setPoints(next)
    compute(next)
  }
  const loadStations = async () => {
    if (!result) return [] as Station[]
    const st = stations ?? await fetchStations(result.id)
    setStations(st)
    if (!st.length) setNotice(t("brak stacji przy tej trasie"))
    return st
  }
  /** breaks every ~2 h of driving - at the stations nearest those spots (15 min). */
  const addBreaks = () => safely(async () => {
    if (!result) return
    const st = await loadStations()
    const { duration_s: D, length_m: L } = result.summary
    const line = result.line
    const taken = points.slice(1, -1).filter((p) => p.place?.stop_s).map((p) => along(line, p.place!) / 1000)
    let next = points
    let added = 0
    for (let sec = 7200; sec < D - 1800; sec += 7200) {
      const target = (sec / D) * L / 1000
      if (taken.some((k) => Math.abs(k - target) < 25)) continue
      const best = st.filter((x) => Math.abs(x.km - target) < 30).sort((a, b) => Math.abs(a.km - target) - Math.abs(b.km - target))[0]
      if (!best) continue
      next = withVia(next, { name: `☕ ${best.name}`, description: `km ${best.km}`, lat: best.lat, lon: best.lon, stop_s: 900, kind: "break" })
      added++
    }
    if (!added) { setNotice(t(D < 9000 ? "trasa krótsza niż ~2,5 h - przerwa niepotrzebna" : "nie znalazłem stacji w miejscach przerw")); return }
    setPoints(next)
    compute(next)
  })
  // light from the map: null = random again; the route needs recomputing after a change
  const onSignal = (lat: number, lon: number, stopS: number | null) => {
    const rest = signalRules.filter((r) => Math.abs(r.lat - lat) > 1e-6 || Math.abs(r.lon - lon) > 1e-6)
    setSignalRules(stopS === null ? rest : [...rest, { lat, lon, stop_s: stopS }])
    setNotice(stopS === null ? t("światło znowu losowe - przelicz trasę") : stopS ? t("tu zawsze czerwone {s} s - przelicz trasę", { s: stopS }) : t("tu zawsze zielone - przelicz trasę"))
  }
  // convoy: every phone gets its own ride (different seed = different wobble), each one starts `gap` seconds after the previous
  const runConvoy = (ids: string[], gap: number) => safely(async () => {
    const r = request()
    if (!r || !result) return
    const at0 = result.departure ? new Date(result.departure).getTime() : Date.now()
    const base = Math.max(at0, Date.now())
    for (let i = 0; i < ids.length; i++) {
      const ride = i === 0 ? result : await computeRide(r)
      const at = new Date(base + i * gap * 1000)
      if (at.getTime() <= Date.now() + 5000) await sendCommand(ids[i], { action: "drive", ride: ride.id })
      else await schedule(ids[i], { ride: ride.id, at: at.toISOString() })
    }
    setNotice(t("konwój: {n} telefony, co {gap} s", { n: ids.length, gap }))
    setConvoy(null)
  })
  const command = (c: Command) => dev && safely(() => sendCommand(dev.id, c).then(() => {}))
  const devRide = dev?.ride ? rides[dev.ride] : undefined
  const active = dev && (dev.state === "driving" || dev.state === "paused")

  // point from the map (long press) → name from the geocoder
  const onLongPress = (lat: number, lon: number) => {
    setPick({ lat, lon, place: null })
    reverse(lat, lon).then((place) => setPick((p) => (p && p.lat === lat && p.lon === lon ? { ...p, place } : p))).catch(() => {})
  }
  const pickPlace = (): Place => pick!.place ?? { name: `${pick!.lat.toFixed(5)}, ${pick!.lon.toFixed(5)}`, lat: pick!.lat, lon: pick!.lon }
  const usePick = (where: "from" | "to" | "via" | "stop") => {
    const place = pickPlace()
    const f = newField(place)
    setPoints((l) => {
      if (where === "from") return [f, ...l.slice(1)]
      if (where === "to") return [...l.slice(0, -1), f]
      if (where === "stop") return withVia(l, { ...place, name: `⏸ ${place.name}`, stop_s: 300, kind: "stop" })
      // "via": into the first empty via field, or else into its place along the route
      const empty = l.findIndex((x, i) => i > 0 && i < l.length - 1 && !x.place)
      if (empty > 0) return l.map((x, i) => (i === empty ? f : x))
      return withVia(l, place)
    })
    setResult(null)
    setPick(null)
  }
  const onMovePoint = (i: number, lat: number, lon: number) => {
    updateField(i, { place: { name: `${lat.toFixed(5)}, ${lon.toFixed(5)}`, lat, lon }, text: "…", suggestions: [] })
    reverse(lat, lon).then((place) => updateField(i, { place, text: place.name })).catch(() => updateField(i, { text: `${lat.toFixed(5)}, ${lon.toFixed(5)}` }))
  }
  // pins only change with the points - otherwise every phone update would interrupt dragging
  const mapPoints = useMemo<MapPoint[]>(() => points.flatMap((p, i) => (p.place ? [{ index: i, place: p.place, label: i === 0 ? "A" : i === points.length - 1 ? "B" : String(i) }] : [])), [points])

  const shownPoi = poi[poiRide]
  const KEY_SIGNS: POIKind[] = ["signal", "camera", "rail", "stop"]
  const mapPoi = (shownPoi?.poi ?? []).filter((p) => prefs.signs === "all" || (prefs.signs === "key" && KEY_SIGNS.includes(p.kind)))
  return (
    <div className="layout">
      <Aside sheet={sheet} setSheet={setSheet}>
        <header>
          <Brand />
          <span className="header-buttons">
            <button className={"ghost small" + (settingsOpen ? " active" : "")} title={t("ustawienia")} onClick={() => setSettingsOpen(!settingsOpen)}><IconSettings /></button>
            <button className="ghost small" title={t("panel deweloperski")} onClick={() => { location.hash = "dev" }}><IconCode /></button>
            <button className="ghost small" title={t("wyloguj")} onClick={() => pb.authStore.clear()}><IconOut /></button>
          </span>
        </header>
        {settingsOpen && <Settings prefs={prefs} traffic={!!profiles?.features?.traffic} />}
        {notice && <p className="notice" onClick={() => setNotice("")}><span>{notice}</span><IconX /></p>}

        <section>
          <h2><span className="no">01</span> {t("urządzenia")} <span className="grow" />
            <button className="small" onClick={() => setQr({ ask: true })}><IconPlus /> {t("dodaj")}</button>
          </h2>
          {devices.length === 0 && <p className="muted">{t("brak - dodaj telefon kodem QR.")}</p>}
          {devices.map((x) => {
            const moving = x.position && x.state !== "waiting" && x.state !== "stopped"
            return (
              <div key={x.id} className={`device ${x.state}` + (x.id === selected ? " selected" : "")} onClick={() => setSelected(x.id)}>
                <span className="bar" />
                <span className="name">{x.name || x.model}</span>
                <span className={"state " + x.state}>{STATE_LABELS[x.state] ?? x.state}</span>
                <span className="meta">
                  {moving ? `${Math.round(x.position!.v * 3.6)} km/h · ${Math.round(x.position!.progress * 100)}% · ×${x.position!.rate} · ` : ""}
                  {ago(x.last_seen)}
                  {" · "}
                  <button className="link" title={t("mój: widzi wszystko jak panel · cudzy: tylko swoje trasy, profile i przebiegi")}
                    onClick={(e) => { e.stopPropagation(); safely(async () => { await pb.collection("devices").update(x.id, { trusted: !x.trusted }) }) }}>
                    {x.trusted ? t("mój") : t("cudzy")}
                  </button>
                </span>
              </div>
            )
          })}
          {dev?.scheduled && (
            <div className="scheduled">
              <IconClock />
              <span>{t("rusza")} {when(new Date(dev.scheduled.at))}{rides[dev.scheduled.ride] ? ` · ${rides[dev.scheduled.ride].name}` : ""}</span>
              <button className="small" onClick={() => safely(async () => { await cancelSchedule(dev.id) })}>{t("anuluj")}</button>
            </div>
          )}
          {dev && active && devRide && <RideCard dev={dev} ride={devRide} onSeek={(fromS) => command({ action: "drive", ride: dev.ride, from_s: fromS, rate: dev.position?.rate })} />}
          {dev && (
            <div className="controls">
              <span className="seg">
                <button title={t("pauza")} onClick={() => command({ action: "pause" })}><IconPause /></button>
                <button title={t("wznów")} onClick={() => command({ action: "resume" })}><IconPlay /></button>
                <button title={t("stop")} onClick={() => command({ action: "stop" })}><IconStop /></button>
              </span>
              <span className="seg">
                {[1, 2, 5, 10].map((r) => <button key={r} className={"mono" + (active && dev.position?.rate === r ? " active" : "")} onClick={() => command({ action: "rate", rate: r })}>×{r}</button>)}
              </span>
              <span className="spacer" />
              <button className="ghost small danger" title={t("usuń urządzenie")} onClick={() => {
                if (confirm(t("usunąć „{name}”? telefon trzeba będzie sparować od nowa.", { name: dev.name }))) safely(async () => { await pb.collection("devices").delete(dev.id); setSelected(null) })
              }}><IconTrash /></button>
            </div>
          )}
        </section>

        <section>
          <h2><span className="no">02</span> {t("trasa")} <span className="grow" />
            <button className="ghost small" title={t("zamień kierunek")} onClick={() => { setPoints((l) => [...l].reverse()); setResult(null) }}><IconSwap /></button>
          </h2>
          <div className="roadbook">
            {points.map((p, i) => {
              const end = i === 0 || i === points.length - 1
              return (
                <div key={i} className={"point" + (end ? " end" : "") + (p.place ? " set" : "")}>
                  <span className="mark">{i === 0 ? "A" : i === points.length - 1 ? "B" : i}</span>
                  <div className="row">
                    <input
                      placeholder={t(i === 0 ? "Skąd" : i === points.length - 1 ? "Dokąd" : "Przez")}
                      value={p.text}
                      className={p.place ? "ok" : ""}
                      onChange={(e) => updateField(i, { text: e.target.value, place: null })}
                      onKeyDown={(e) => { if (e.key === "Enter") safely(async () => {
                        const res = await search(p.text)
                        if (!res.length) setNotice(t("nic nie znalazłem dla „{q}”", { q: p.text }))
                        updateField(i, { suggestions: res })
                      }) }}
                    />
                    {!end && <button className="ghost small" title={t("usuń punkt")} onClick={() => { setPoints((l) => l.filter((_, j) => j !== i)); setResult(null) }}><IconX /></button>}
                  </div>
                  {!end && p.place && (
                    <div className="stop-row">
                      {p.place.kind === "fuel" ? <IconFuel /> : p.place.kind === "break" ? <IconCoffee /> : <IconPause />} {t("postój")}
                      <input type="number" min={0} max={720} value={Math.round((p.place.stop_s ?? 0) / 60)}
                        onChange={(e) => updateField(i, { place: { ...p.place!, stop_s: Math.max(0, +e.target.value) * 60, kind: p.place!.kind ?? "stop" } })} />
                      {t("min")}
                    </div>
                  )}
                  {p.suggestions.map((m, k) => (
                    <div key={k} className="suggestion" onClick={() => updateField(i, { place: m, text: m.name, suggestions: [] })}>
                      {m.name}<small className="muted">{m.description}</small>
                    </div>
                  ))}
                </div>
              )
            })}
          </div>
          <div className="buttons">
            <button className="small" onClick={() => { setPoints((l) => [...l.slice(0, -1), newField(), l[l.length - 1]]); setResult(null) }}><IconPlus /> {t("punkt po drodze")}</button>
          </div>

          <h2 style={{ marginTop: 18 }}>{t("styl jazdy")} <span className="grow" /></h2>
          <div className="seg wide">
            {Object.entries(PROFILE_LABELS).map(([n, label]) => (
              <button key={n} className={profile === n && !preset ? "active" : ""} onClick={() => { setProfile(n); setClasses({}); setPreset(null); setResult(null) }}>{label}</button>
            ))}
          </div>
          {presets.length > 0 && (
            <div className="presets">
              {presets.map((pr) => (
                <span key={pr.id} className={"preset" + (preset === pr.id ? " active" : "")}>
                  <button className="small" onClick={() => { setProfile(pr.base); setClasses(pr.classes ?? {}); setPreset(pr.id); setResult(null) }}>{pr.name}</button>
                  <button className="ghost small" title={t("usuń profil")} onClick={() => { if (confirm(t("wywalić profil „{name}”?", { name: pr.name }))) safely(async () => { await pb.collection("presets").delete(pr.id); setPresets(await fetchPresets()); if (preset === pr.id) setPreset(null) }) }}><IconX /></button>
                </span>
              ))}
            </div>
          )}
          <button className="link" onClick={() => setSlidersOpen(!slidersOpen)}>{slidersOpen ? "▾" : "▸"} {t("prędkości na drogach")}{Object.keys(classes).length ? ` (${t("zmienione")})` : ""}</button>
          {slidersOpen && Object.keys(classes).length > 0 && (
            <button className="small" onClick={() => {
              const name = prompt(t("nazwa profilu"), t("mój {profile}", { profile: PROFILE_LABELS[profile] ?? profile }))
              if (name) safely(async () => {
                const pr = await pb.collection("presets").create<Preset>({ name, base: profile, classes })
                setPresets(await fetchPresets()); setPreset(pr.id); setNotice(t("zapisane jako „{name}”", { name }))
              })
            }}><IconSave /> {t("zapisz jako profil")}</button>
          )}
          {slidersOpen && profiles?.classes.map((k) => {
            const r = classes[k] ?? base[k]
            if (!r) return null
            const set = (from: number, to: number) => { setClasses({ ...classes, [k]: { from: Math.min(from, to), to: Math.max(from, to) } }); setResult(null) }
            return (
              <div key={k} className="slider">
                <span>{CLASS_LABELS[k] ?? k}</span>
                <input type="number" min={5} max={300} value={r.from} onChange={(e) => set(+e.target.value, r.to)} />
                <span className="muted">–</span>
                <input type="number" min={5} max={300} value={r.to} onChange={(e) => set(r.from, +e.target.value)} />
                <small className="muted">km/h</small>
              </div>
            )
          })}
          <div className="opts">
            <label><input type="checkbox" checked={roundTrip} onChange={(e) => { setRoundTrip(e.target.checked); if (e.target.checked) setLoop(false); setResult(null) }} /> {t("tam i z powrotem")}</label>
            <label><input type="checkbox" checked={loop} onChange={(e) => { setLoop(e.target.checked); if (e.target.checked) setRoundTrip(false); setResult(null) }} /> {t("w kółko")}</label>
            <label title={t("po zielonym kolejne światła w ciągu ~2 km prawie zawsze też zielone")}><input type="checkbox" checked={greenWave} onChange={(e) => { setGreenWave(e.target.checked); setResult(null) }} /> {t("zielona fala")}</label>
          </div>
          {signalRules.length > 0 && (
            <div className="rules muted">
              {t("światła z mapy: {red} czerwone, {green} zielone", { red: signalRules.filter((r) => r.stop_s > 0).length, green: signalRules.filter((r) => !r.stop_s).length })}
              <button className="link" onClick={() => { setSignalRules([]); setResult(null) }}>{t("wyczyść")}</button>
            </div>
          )}
          <div className="start-at">
            <span>{t("start")}</span>
            <input type="datetime-local" value={startAt} onChange={(e) => { setStartAt(e.target.value); setResult(null) }} />
            {startAt ? <button className="small" onClick={() => { setStartAt(""); setResult(null) }}>{t("teraz")}</button> : <span className="muted">{t("teraz")}</span>}
          </div>
          <div className="actions">
            <button className="primary block" disabled={busy} onClick={() => { setStations(null); compute() }}>{busy ? t("liczę...") : t("policz trasę")} <IconArrow /></button>
            <button disabled={busy} title={t("zapisz trasę")} onClick={() => {
              const r = request(); if (!r) return
              const name = prompt(t("nazwa trasy"), points.map((p) => p.text).join(" → "))
              if (name) safely(async () => {
                await pb.collection("routes").create({ name, points: r.points, settings: { profile, classes: r.classes ?? null, loop, round_trip: roundTrip } })
                await loadSaved(); setNotice(t("zapisano „{name}”", { name }))
              })
            }}><IconSave /></button>
          </div>
          {result && (
            <div className="result">
              <div className="title">{result.name}</div>
              <div className="sheet">
                <div><span>{t("dystans")}</span><b>{km(result.summary.length_m)}</b></div>
                <div><span>{t("czas")}</span><b>{duration(result.summary.duration_s)}</b></div>
                <div><span>{t("średnio")}</span><b>{Math.round(result.summary.avg_kmh)}</b></div>
                <div><span>{t("max")}</span><b>{Math.round(result.summary.vmax_kmh)}</b></div>
              </div>
              <div className="facts">
                <span>{t("ruch")} <b>{trafficLabel(result.summary.traffic ?? 0)}</b>{result.live ? ` · ${t("TomTom na żywo")}` : ""}</span>
                <span>{t("wyprzedzeń")} <b>{result.summary.overtakes ?? 0}</b></span>
                <span>{t("postojów")} <b>{result.summary.stops}</b></span>
                <span>{t("źródło")} <b>{result.summary.source}</b></span>
              </div>
              {result.speed && result.speed.length > 1 && <SpeedChart data={result.speed} />}
              {shownPoi && Object.keys(shownPoi.counts).length > 0 && <SignCounts counts={shownPoi.counts} />}
              <div className="buttons">
                <button className="small" disabled={busy} onClick={() => safely(async () => { await loadStations() })}><IconFuel /> {t("stacje")}</button>
                <button className="small" disabled={busy} onClick={addBreaks}><IconCoffee /> {t("przerwy co 2 h")}</button>
              </div>
              {stations && stations.length > 0 && (
                <div className="stations">
                  {stations.map((st, k) => (
                    <div key={k} className="station">
                      <span className="km">km {st.km}</span>
                      <span>{st.name}{st.off > 120 ? <small className="muted"> · {t("{m} m od trasy", { m: st.off })}</small> : null}</span>
                      <button className="small" disabled={busy} onClick={() => addStation(st)}>+10 min</button>
                    </div>
                  ))}
                </div>
              )}
              {(() => {
                const at = result.departure ? new Date(result.departure) : null
                const later = at && at.getTime() > Date.now() + 60000
                if (!dev) return <button className="primary block" disabled>{t("wybierz urządzenie")}</button>
                return later
                  ? <button className="primary block" disabled={busy} onClick={() => safely(async () => {
                      await schedule(dev.id, { ride: result.id, at: at!.toISOString() })
                      setNotice(t("„{name}” ruszy {when}", { name: dev.name, when: when(at!) }))
                    })}><span><IconClock /></span>{t("zaplanuj")} · {dev.name} · {when(at!)}<IconArrow /></button>
                  : <button className="primary block" disabled={busy} onClick={() => safely(async () => {
                      await sendCommand(dev.id, { action: "drive", ride: result.id })
                      setNotice(t("wysłano do „{name}”", { name: dev.name }))
                    })}><span style={{ display: "flex", gap: 8, alignItems: "center" }}><IconPhone /> {t("jedź")} · {dev.name}</span><IconArrow /></button>
              })()}
              {devices.length > 1 && !convoy && <button className="small" onClick={() => setConvoy({ ids: devices.map((d) => d.id), gap: 30 })}>{t("konwój – kilka telefonów naraz")}</button>}
              {convoy && (
                <div className="convoy">
                  {devices.map((d) => (
                    <label key={d.id}><input type="checkbox" checked={convoy.ids.includes(d.id)} onChange={(e) => setConvoy({ ...convoy, ids: e.target.checked ? [...convoy.ids, d.id] : convoy.ids.filter((x) => x !== d.id) })} /> {d.name || d.model}</label>
                  ))}
                  <label>{t("odstęp")} <input type="number" min={0} max={3600} value={convoy.gap} onChange={(e) => setConvoy({ ...convoy, gap: Math.max(0, +e.target.value) })} /> s</label>
                  <div className="buttons">
                    <button className="primary" disabled={busy || convoy.ids.length < 2} onClick={() => runConvoy(devices.map((d) => d.id).filter((id) => convoy.ids.includes(id)), convoy.gap)}>{t("jedziemy")} ({convoy.ids.length})</button>
                    <button className="small" onClick={() => setConvoy(null)}>{t("anuluj")}</button>
                  </div>
                </div>
              )}
            </div>
          )}
          {!result && active && shownPoi && Object.keys(shownPoi.counts).length > 0 && (
            <div style={{ marginTop: 14 }}><SignCounts counts={shownPoi.counts} /></div>
          )}
        </section>

        <section>
          {recorded.length > 0 && (
            <>
              <h2><span className="no">03</span> {t("nagrane jazdy")} <span className="grow" /></h2>
              {recorded.map((r) => (
                <div key={r.id} className="saved">
                  <span onClick={() => fetchRideInfo(r.id).then((i) => setResult({ id: r.id, name: i.name, summary: i.summary, line: i.line, speed: i.speed }))}>
                    <span className="n">{r.name}</span> <small className="muted mono">· {km(r.summary.length_m)} · {duration(r.summary.duration_s)}</small>
                  </span>
                  <span>
                    {dev && <button className="small" title={t("odtwórz na „{name}”", { name: dev.name })} onClick={() => safely(async () => { await sendCommand(dev.id, { action: "drive", ride: r.id }); setNotice(t("odtwarzam „{ride}” na „{name}”", { ride: r.name, name: dev.name })) })}><IconPlay /></button>}
                    <button className="ghost small" title={t("usuń")} onClick={() => { if (confirm(t("wywalić nagranie „{name}”?", { name: r.name }))) safely(async () => { await pb.collection("rides").delete(r.id); setRecorded(await fetchRecorded()) }) }}><IconTrash /></button>
                  </span>
                </div>
              ))}
            </>
          )}
          <h2 style={{ marginTop: recorded.length ? 18 : 0 }}><span className="no">{recorded.length ? "04" : "03"}</span> {t("zapisane")} <span className="grow" /></h2>
          {saved.length === 0 && <p className="muted">{t("brak - policz trasę i zapisz ją przyciskiem obok „Policz”.")}</p>}
          {saved.map((route) => (
            <div key={route.id} className="saved" onClick={() => {
              setPoints(route.points.map((m) => newField(m)))
              setProfile(route.settings?.profile ?? "normal"); setClasses(route.settings?.classes ?? {})
              setLoop(!!route.settings?.loop); setRoundTrip(!!route.settings?.round_trip); setResult(null)
            }}>
              <span><span className="n">{route.name}</span> <small className="muted">· {PROFILE_LABELS[route.settings?.profile] ?? route.settings?.profile}</small></span>
              <button className="ghost small" title={t("usuń")} onClick={(e) => { e.stopPropagation(); if (confirm(t("usunąć „{name}”?", { name: route.name }))) safely(async () => { await pb.collection("routes").delete(route.id); await loadSaved() }) }}><IconTrash /></button>
            </div>
          ))}
        </section>
      </Aside>
      <main>
        <MapView
          line={result?.line ?? (active ? devRide?.line ?? null : null)}
          tracking={!result && active ? dev : null}
          devices={devices} selected={selected}
          points={mapPoints}
          pick={pick}
          onLongPress={onLongPress}
          onMovePoint={onMovePoint}
          stations={result ? stations ?? [] : []}
          traffic={!!profiles?.features?.traffic}
          onStation={(st) => addStation(st)}
          poi={mapPoi}
          theme={prefs.theme} setTheme={prefs.setTheme}
          showTraffic={prefs.traffic} setShowTraffic={prefs.setTraffic}
          showPoi={prefs.signs !== "none"} setShowPoi={(b) => prefs.setSigns(b ? "all" : "none")}
          accent={prefs.accent}
          signalRules={signalRules} onSignal={onSignal}
          marker={prefs.marker} thick={prefs.thick}
        />
        {pick && (
          <div className="pick-menu">
            <div className="pick-name">{pick.place ? pick.place.name : "…"}</div>
            <div className="buttons">
              <button className="small" onClick={() => usePick("from")}>A · {t("skąd")}</button>
              <button className="small" onClick={() => usePick("via")}>{t("przez")}</button>
              <button className="small" onClick={() => usePick("to")}>B · {t("dokąd")}</button>
              <button className="small" onClick={() => usePick("stop")}><IconPause /> {t("postój")}</button>
              <button className="ghost small" onClick={() => setPick(null)}><IconX /></button>
            </div>
          </div>
        )}
      </main>
      {qr && "ask" in qr && (
        <div className="backdrop" onClick={() => setQr(null)}>
          <div className="dialog" onClick={(e) => e.stopPropagation()}>
            <h2>{t("czyj to telefon?")}</h2>
            <p className="muted">{t("twój widzi i zmienia wszystko jak panel. cudzy widzi tylko swoje trasy, profile i przebiegi oraz to, co mu każesz jechać. da się to potem przełączyć przy urządzeniu.")}</p>
            <div className="buttons">
              {([[true, t("mój")], [false, t("cudzy")]] as const).map(([trusted, label]) => (
                <button key={label} className={trusted ? "primary" : ""} onClick={() => safely(async () => {
                  const p = await createPairing(trusted)
                  setQr({ image: await QRCode.toDataURL(p.link, { width: 260, margin: 1 }), code: p.code, expires: p.expires, trusted })
                })}>{label}</button>
              ))}
            </div>
          </div>
        </div>
      )}
      {qr && "code" in qr && (
        <div className="backdrop" onClick={() => setQr(null)}>
          <div className="dialog" onClick={(e) => e.stopPropagation()}>
            <h2>{t(qr.trusted ? "dodaj swój telefon" : "dodaj cudzy telefon")}</h2>
            <img src={qr.image} alt={t("kod QR")} />
            <p>{t("zeskanuj zwykłym aparatem w telefonie z HPTM")}<br />{t("albo wpisz w apce kod:")}</p>
            <b className="code">{qr.code}</b>
            <p className="muted">{t("ważny do {time}, jednorazowy", { time: new Date(qr.expires.replace(" ", "T")).toLocaleTimeString(locale) })}</p>
            <button onClick={() => setQr(null)}>{t("zamknij")}</button>
          </div>
        </div>
      )}
    </div>
  )
}

function Brand() {
  return (
    <div className="brand">
      <h1>HPTM</h1>
      <span className="hazard" />
      <small>{(window as { HPTM_VERSION?: string }).HPTM_VERSION ?? t("symulator jazdy")}</small>
    </div>
  )
}

function SignCounts({ counts }: { counts: Record<string, number> }) {
  return (
    <div className="signs">
      {POI_ORDER.filter((k) => counts[k]).map((k) => (
        <span key={k} title={POI_LABELS[k]}><img src={signURL(k)} alt="" />{counts[k]}</span>
      ))}
    </div>
  )
}

// ---- settings (kept in the browser) ----

const ACCENTS = [
  { name: t("znak"), value: "#ffc61a", ink: "#171300" },
  { name: t("neon"), value: "#3ef0c8", ink: "#00140f" },
  { name: t("sygnał"), value: "#ff5b45", ink: "#1a0500" },
  { name: t("lód"), value: "#7cc4ff", ink: "#001426" },
  { name: t("fiolet"), value: "#c69bff", ink: "#12002a" },
]

type Prefs = ReturnType<typeof usePrefs>

function usePrefs() {
  const stored = <T,>(key: string, def: T): [T, (v: T) => void] => {
    // eslint-disable-next-line react-hooks/rules-of-hooks
    const [v, setV] = useState<T>(() => { const x = localStorage.getItem(key); return x === null ? def : JSON.parse(x) as T })
    return [v, (n: T) => { localStorage.setItem(key, JSON.stringify(n)); setV(n) }]
  }
  const [theme, setTheme] = stored<Theme>("hptm.theme", localStorage.getItem("theme") === "light" ? "light" : "dark")
  const [traffic, setTraffic] = stored("hptm.traffic", localStorage.getItem("traffic") !== "0")
  const [signs, setSigns] = stored<"all" | "key" | "none">("hptm.signs", localStorage.getItem("hptm.poi") === "false" ? "none" : "all")
  const [accent, setAccent] = stored("hptm.accent", ACCENTS[0].value)
  const [marker, setMarker] = stored<MarkerStyle>("hptm.marker", "arrow")
  const [thick, setThick] = stored("hptm.thick", false)
  const [notify, setNotifyRaw] = stored("hptm.notify", false)
  const setNotify = (on: boolean) => {
    if (on && "Notification" in window && Notification.permission !== "granted") {
      Notification.requestPermission().then((p) => setNotifyRaw(p === "granted"))
      return
    }
    setNotifyRaw(on)
  }
  useEffect(() => {
    const a = ACCENTS.find((x) => x.value === accent) ?? ACCENTS[0]
    document.documentElement.style.setProperty("--accent", a.value)
    document.documentElement.style.setProperty("--accent-ink", a.ink)
    document.querySelector('meta[name="theme-color"]')?.setAttribute("content", "#141510")
  }, [accent])
  return { theme, setTheme, traffic, setTraffic, signs, setSigns, accent, setAccent, marker, setMarker, thick, setThick, notify, setNotify }
}

function Settings({ prefs, traffic }: { prefs: Prefs; traffic: boolean }) {
  return (
    <div className="settings">
      <div className="set-row">
        <span>{t("akcent")}</span>
        <span className="swatches">
          {ACCENTS.map((a) => (
            <button key={a.value} title={a.name} className={"swatch" + (prefs.accent === a.value ? " active" : "")} style={{ background: a.value }} onClick={() => prefs.setAccent(a.value)} />
          ))}
        </span>
      </div>
      <div className="set-row">
        <span>{t("język")}</span>
        <span className="seg">
          {([["pl", "polski"], ["en", "english"]] as const).map(([l, label]) => (
            <button key={l} className={lang === l ? "active" : ""} onClick={() => lang !== l && setLang(l)}>{label}</button>
          ))}
        </span>
      </div>
      <div className="set-row">
        <span>{t("mapa")}</span>
        <span className="seg">
          <button className={prefs.theme === "dark" ? "active" : ""} onClick={() => prefs.setTheme("dark")}>{t("ciemna")}</button>
          <button className={prefs.theme === "light" ? "active" : ""} onClick={() => prefs.setTheme("light")}>{t("jasna")}</button>
        </span>
      </div>
      <div className="set-row">
        <span>{t("znaki")}</span>
        <span className="seg">
          {([["all", t("wszystkie")], ["key", t("ważne")], ["none", t("żadne")]] as const).map(([v, l]) => (
            <button key={v} className={prefs.signs === v ? "active" : ""} title={v === "key" ? t("światła, fotoradary, przejazdy, STOP") : undefined} onClick={() => prefs.setSigns(v)}>{l}</button>
          ))}
        </span>
      </div>
      <div className="set-row">
        <span>{t("telefon")}</span>
        <span className="seg">
          {([["arrow", t("strzałka")], ["car", t("autko")], ["dot", t("kropka")]] as const).map(([v, l]) => (
            <button key={v} className={prefs.marker === v ? "active" : ""} onClick={() => prefs.setMarker(v)}>{l}</button>
          ))}
        </span>
      </div>
      <div className="set-row">
        <span>{t("inne")}</span>
        <span style={{ display: "flex", gap: 14, flexWrap: "wrap" }}>
          {traffic && <label><input type="checkbox" checked={prefs.traffic} onChange={(e) => prefs.setTraffic(e.target.checked)} /> {t("ruch")}</label>}
          <label><input type="checkbox" checked={prefs.thick} onChange={(e) => prefs.setThick(e.target.checked)} /> {t("gruba trasa")}</label>
          <label title={t("dojechał / stanął / błąd - gdy panel jest otwarty")}><input type="checkbox" checked={prefs.notify} onChange={(e) => prefs.setNotify(e.target.checked)} /> {t("powiadomienia")}</label>
        </span>
      </div>
      <MapSettings />
    </div>
  )
}

type Sheet = "peek" | "half" | "full"

/**
 * left column on desktop; on a phone a sheet that slides up under the map (the map shrinks above it).
 * handle: tap toggles, drag snaps to the nearest of three heights.
 */
function Aside({ sheet, setSheet, children }: { sheet: Sheet; setSheet: (s: Sheet) => void; children: ReactNode }) {
  const ref = useRef<HTMLElement>(null)
  const drag = useRef<{ y: number; h: number } | null>(null)
  const start = (y: number) => { drag.current = { y, h: ref.current!.getBoundingClientRect().height }; ref.current!.style.transition = "none" }
  const move = (y: number) => { if (drag.current) ref.current!.style.height = `${Math.max(90, drag.current.h + drag.current.y - y)}px` }
  const end = (y: number) => {
    const d = drag.current
    drag.current = null
    const el = ref.current!
    el.style.transition = ""
    el.style.height = ""
    if (!d) return
    if (Math.abs(d.y - y) < 8) { setSheet(sheet === "full" ? "peek" : sheet === "peek" ? "half" : "full"); return }
    const h = (d.h + d.y - y) / window.innerHeight
    setSheet(h > 0.7 ? "full" : h > 0.3 ? "half" : "peek")
  }
  return (
    <aside ref={ref} className={"sheet-" + sheet}>
      <div className="handle"
        onTouchStart={(e) => start(e.touches[0].clientY)}
        onTouchMove={(e) => move(e.touches[0].clientY)}
        onTouchEnd={(e) => end(e.changedTouches[0].clientY)}
        onClick={(e) => { if (e.detail && !("ontouchstart" in window)) setSheet(sheet === "full" ? "peek" : "full") }}
      ><span /></div>
      {children}
    </aside>
  )
}

/** a phone's ride: speedometer, progress ruler (drag to jump), what's left, arrival time. */
function RideCard({ dev, ride, onSeek }: { dev: Device; ride: RideInfo; onSeek: (fromS: number) => void }) {
  const [seek, setSeek] = useState<number | null>(null) // ruler being dragged (0-1), before release
  const p = dev.position!
  const total = ride.summary.duration_s
  const sp = p?.lat && ride.line?.length > 1 ? splitLine(ride.line, [p.lat, p.lon], p.progress) : null
  const leftS = Math.max(0, (1 - p.progress) * total) / Math.max(0.1, p.rate || 1)
  const shown = seek ?? p.progress
  const commit = () => { if (seek !== null) { onSeek(Math.round(seek * total)); setSeek(null) } }
  return (
    <div className="ride-card">
      <div className="route-name">{ride.name}</div>
      <div className="readout">
        <span className="speed">{Math.round((p.v || 0) * 3.6)}</span><span className="unit">km/h</span>
        <span className="rate">×{p.rate || 1}</span>
      </div>
      <div className="ruler" title={t("przeciągnij, żeby przeskoczyć")}>
        <span className="track" />
        <span className="fill" style={{ width: `${shown * 100}%` }} />
        <span className="ticks" />
        <span className="knob" style={{ left: `${shown * 100}%` }} />
        <input type="range" min={0} max={1000} value={Math.round(shown * 1000)} aria-label={t("skocz do")}
          onChange={(e) => setSeek(+e.target.value / 1000)}
          onPointerUp={commit} onTouchEnd={commit} onKeyUp={commit} />
      </div>
      {seek !== null
        ? <div className="trip"><div><b>{Math.round(seek * 100)}%</b><span>{t("skok do")}</span></div><div><b>{duration(seek * total)}</b><span>{t("od startu")}</span></div></div>
        : <div className="trip">
            <div><b>{sp ? km(sp.remainingM) : "?"}</b><span>{t("zostało")}</span></div>
            <div><b>{duration(leftS)}</b><span>{t("jazdy")}</span></div>
            <div><b>{dev.state === "paused" ? t("pauza") : clock(new Date(Date.now() + leftS * 1000))}</b><span>{t("dojazd")}</span></div>
          </div>}
      {ride.speed && ride.speed.length > 1 && <SpeedChart data={ride.speed} />}
    </div>
  )
}

// browser notification when a phone finishes (panel has to be open - when closed, the server sends ntfy)
function notifyState(old: Device, now: Device) {
  if (old.state === now.state || (old.state !== "driving" && old.state !== "paused")) return
  if (!("Notification" in window) || Notification.permission !== "granted") return
  const name = now.name || now.model
  const msg = now.state === "arrived" ? t("{name} dojechał 🏁", { name }) : now.state === "error" ? t("{name} – błąd jazdy", { name }) : now.state === "stopped" || now.state === "waiting" ? t("{name} zatrzymany", { name }) : ""
  if (msg) new Notification("hptm", { body: msg, tag: now.id })
}
