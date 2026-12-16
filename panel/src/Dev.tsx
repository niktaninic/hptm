import { useCallback, useEffect, useMemo, useRef, useState } from "react"
import { pb, duration } from "./api"

/** panel deweloperski: co robi serwer, ile zapytań do jakich usług, limity, baza, mapa, logi. */

type Counter = { requests: number; errors: number; cached: number; ms: number; max_ms: number; bytes: number; last: string; last_err?: string }
type Call = { time: string; service: string; method: string; path: string; status: number; ms: number; bytes: number; err?: string }
type DevData = {
  server: { version: string; built: string; go: string; pocketbase: string; started: string; uptime_s: number; goroutines: number; mem_alloc: number; mem_sys: number; gc: number; cpus: number; tz: string }
  storage: { data_db: number; aux_db: number; data_dir: number; map_file: number }
  collections: { devices: number; rides: number; routes: number; pairings: number; cache: number; stats: number; cache_by_kind: { kind: string; count: number }[] | null }
  map: { available: boolean; version: { build: string; size: number; downloaded: string; download_time: string }; updating: boolean; error: string }
  config: Record<string, unknown>
  limits: Record<string, number>
  out: Record<string, Counter>
  out_today: Record<string, Counter>
  in: ({ route: string } & Counter)[] | null
  recent: Call[]
  history: { day: string; services: Record<string, Counter> | null }[]
  day: string
  realtime: number
  devices: { id: string; name: string; model: string; state: string; ride: string; last_seen: string; created: string; scheduled: unknown }[]
  cron: { id: string; expr: string }[]
  logs: { id: string; created: string; level: number; message: string; data: Record<string, unknown> }[] | null
}

// usługi w stałej kolejności = stałe kolory (paleta sprawdzona walidatorem na tle #161b21)
const SERVICES = ["nominatim", "valhalla", "graphhopper", "tomtom", "tomtom-tiles", "overpass", "protomaps"]
const COLORS = ["#338ced", "#e76624", "#00a888", "#d28e05", "#e24d8b", "#0aac23", "#9887ef"]
const LABELS: Record<string, string> = {
  nominatim: "Nominatim (wyszukiwanie)", valhalla: "Valhalla (trasy)", graphhopper: "GraphHopper (trasy)",
  tomtom: "TomTom (ruch na trasie)", "tomtom-tiles": "TomTom (kafelki ruchu)", overpass: "Overpass (stacje)", protomaps: "Protomaps (mapa)",
}
const PINGABLE = new Set(["nominatim", "valhalla", "graphhopper", "tomtom", "overpass"])
const color = (s: string) => COLORS[SERVICES.indexOf(s)] ?? "#9aa0a6"

const bytes = (n: number) => (n >= 1 << 30 ? `${(n / (1 << 30)).toFixed(2)} GB` : n >= 1 << 20 ? `${(n / (1 << 20)).toFixed(1)} MB` : n >= 1024 ? `${Math.round(n / 1024)} kB` : `${n} B`)
const t = (s: string) => (s && !s.startsWith("0001") ? new Date(s.replace(" ", "T")).toLocaleString("pl-PL", { day: "numeric", month: "numeric", hour: "2-digit", minute: "2-digit", second: "2-digit" }) : "–")
const avg = (c?: Counter) => (c && c.requests ? Math.round(c.ms / c.requests) : 0)
const LEVELS: Record<number, string> = { 4: "WARN", 8: "ERROR" }

export function Dev({ onBack }: { onBack: () => void }) {
  const [d, setD] = useState<DevData | null>(null)
  const [err, setErr] = useState("")
  const [live, setLive] = useState(true)
  const [filter, setFilter] = useState("")
  const [msg, setMsg] = useState("")
  const [pings, setPings] = useState<Record<string, string>>({})

  const load = useCallback(() => pb.send<DevData>("/api/hptm/dev", {}).then((x) => { setD(x); setErr("") }).catch((e) => setErr(String(e?.message ?? e))), [])
  useEffect(() => { load() }, [load])
  useEffect(() => { if (!live) return; const i = setInterval(load, 5000); return () => clearInterval(i) }, [live, load])

  const act = async (label: string, f: () => Promise<unknown>) => {
    setMsg(`${label}…`)
    try { const r = await f(); setMsg(`${label}: ${JSON.stringify(r)}`); load() } catch (e: unknown) { setMsg(`${label}: ${(e as Error).message}`) }
  }
  const ping = async (s: string) => {
    setPings((p) => ({ ...p, [s]: "…" }))
    try {
      const r = await pb.send<{ ok: boolean; ms: number; error?: string }>(`/api/hptm/dev/ping/${s}`, { method: "POST" })
      setPings((p) => ({ ...p, [s]: r.ok ? `✓ ${r.ms} ms` : `✗ ${r.error}` }))
    } catch (e: unknown) { setPings((p) => ({ ...p, [s]: `✗ ${(e as Error).message}` })) }
    load()
  }

  const services = useMemo(() => {
    if (!d) return []
    const all = new Set([...SERVICES.filter((s) => d.out[s] || d.out_today[s] || PINGABLE.has(s)), ...Object.keys(d.out)])
    return [...all]
  }, [d])

  if (!d) return <div className="dev"><header><button onClick={onBack}>← panel</button><h1>dev</h1></header>{err ? <p className="error">{err}</p> : <p className="muted">wczytuję...</p>}</div>
  const s = d.server
  const recent = filter ? d.recent.filter((c) => c.service === filter) : d.recent

  return (
    <div className="dev">
      <header>
        <button onClick={onBack}>← panel</button>
        <h1>dev</h1>
        <span className="muted">wersja <code>{s.version}</code>{s.built ? ` · build ${t(s.built)}` : ""}</span>
        <label className="live"><input type="checkbox" checked={live} onChange={(e) => setLive(e.target.checked)} /> na żywo (5 s)</label>
        <button className="small" onClick={load}>odśwież</button>
      </header>
      {err && <p className="notice">{err}</p>}
      {msg && <p className="notice" onClick={() => setMsg("")}>{msg} ✕</p>}

      <div className="tiles">
        <Tile label="działa od" value={duration(s.uptime_s)} sub={t(s.started)} />
        <Tile label="pamięć" value={bytes(s.mem_alloc)} sub={`z ${bytes(s.mem_sys)} · GC ${s.gc}×`} />
        <Tile label="gorutyny" value={String(s.goroutines)} sub={`${s.cpus} CPU`} />
        <Tile label="realtime" value={String(d.realtime)} sub="połączonych (panel + telefony)" />
        <Tile label="baza" value={bytes(d.storage.data_db)} sub={`logi ${bytes(d.storage.aux_db)} · katalog ${bytes(d.storage.data_dir)}`} />
        <Tile label="mapa" value={d.map.available ? bytes(d.map.version.size || d.storage.map_file) : "brak"} sub={d.map.updating ? "pobiera się..." : d.map.version.build || d.map.error} />
        <Tile label="przebiegi" value={String(d.collections.rides)} sub={`trasy ${d.collections.routes} · urządzenia ${d.collections.devices}`} />
        <Tile label="wersje" value={s.go.replace("go", "Go ")} sub={`PocketBase ${s.pocketbase} · strefa ${s.tz}`} />
      </div>

      <section>
        <h2>usługi zewnętrzne · dziś ({d.day})</h2>
        <div className="table-wrap">
          <table>
            <thead><tr><th>usługa</th><th>dziś</th><th>limit</th><th>z pamięci</th><th>błędy</th><th>śr. / max</th><th>dane</th><th>od startu</th><th>ostatnio</th><th></th></tr></thead>
            <tbody>
              {services.map((name) => {
                const c = d.out_today[name], all = d.out[name], lim = d.limits[name]
                const used = c?.requests ?? 0
                return (
                  <tr key={name}>
                    <td><span className="dot" style={{ background: color(name) }} />{LABELS[name] ?? name}</td>
                    <td className="num">{used}</td>
                    <td>{lim ? <Quota used={used} limit={lim} /> : <span className="muted">–</span>}</td>
                    <td className="num">{c?.cached ?? 0}</td>
                    <td className={"num" + (c?.errors ? " bad" : "")} title={c?.last_err}>{c?.errors ?? 0}</td>
                    <td className="num">{avg(c)} / {c?.max_ms ?? 0} ms</td>
                    <td className="num">{bytes(c?.bytes ?? 0)}</td>
                    <td className="num">{all?.requests ?? 0}</td>
                    <td>{t(c?.last ?? all?.last ?? "")}{c?.last_err ? <div className="bad small-text">{c.last_err}</div> : null}</td>
                    <td>{PINGABLE.has(name) && <button className="small" onClick={() => ping(name)}>sprawdź</button>} <small>{pings[name]}</small></td>
                  </tr>
                )
              })}
            </tbody>
          </table>
        </div>
      </section>

      <section>
        <h2>historia zapytań (30 dni)</h2>
        <History history={d.history} />
      </section>

      <div className="cols">
        <section>
          <h2>zapytania do serwera <small className="muted">od startu</small></h2>
          <div className="table-wrap">
            <table>
              <thead><tr><th>trasa</th><th>ile</th><th>błędy 5xx</th><th>śr. / max</th><th>ostatnio</th></tr></thead>
              <tbody>{(d.in ?? []).map((r) => (
                <tr key={r.route}><td><code>{r.route}</code></td><td className="num">{r.requests}</td><td className={"num" + (r.errors ? " bad" : "")}>{r.errors}</td><td className="num">{avg(r)} / {r.max_ms} ms</td><td>{t(r.last)}</td></tr>
              ))}</tbody>
            </table>
          </div>
        </section>
        <section>
          <h2>baza</h2>
          <table>
            <tbody>
              {(["devices", "rides", "routes", "pairings", "cache", "stats"] as const).map((k) => <tr key={k}><td><code>{k}</code></td><td className="num">{d.collections[k]}</td></tr>)}
            </tbody>
          </table>
          <h3>pamięć podręczna</h3>
          <table>
            <tbody>
              {(d.collections.cache_by_kind ?? []).map((c) => (
                <tr key={c.kind}><td><code>{c.kind || "(bez rodzaju)"}</code></td><td className="num">{c.count}</td>
                  <td><button className="small danger" onClick={() => confirm(`wyczyścić pamięć „${c.kind}”?`) && act("czyszczenie", () => pb.send("/api/hptm/dev/cache/clear", { method: "POST", body: { kind: c.kind } }))}>wyczyść</button></td></tr>
              ))}
            </tbody>
          </table>
          <h3>mapa</h3>
          <p className="muted">
            {d.map.available ? <>build <code>{d.map.version.build}</code> · {bytes(d.map.version.size)} · pobrana {t(d.map.version.downloaded)} w {d.map.version.download_time}</> : "nie ma pliku mapy"}
            {d.map.error && <span className="bad"> · {d.map.error}</span>}
          </p>
          <button className="small" disabled={d.map.updating} onClick={() => act("aktualizacja mapy", () => pb.send("/api/hptm/map/update", { method: "POST" }))}>{d.map.updating ? "pobiera się..." : "sprawdź nowszą mapę"}</button>
        </section>
      </div>

      <section>
        <h2>Ostatnie wywołania usług
          <select value={filter} onChange={(e) => setFilter(e.target.value)}>
            <option value="">wszystkie</option>
            {services.map((x) => <option key={x} value={x}>{x}</option>)}
          </select>
        </h2>
        <div className="table-wrap tall">
          <table>
            <thead><tr><th>kiedy</th><th>usługa</th><th>zapytanie</th><th>status</th><th>czas</th><th>dane</th></tr></thead>
            <tbody>{recent.map((c, i) => (
              <tr key={i}>
                <td>{t(c.time)}</td>
                <td><span className="dot" style={{ background: color(c.service) }} />{c.service}</td>
                <td><code>{c.method} {c.path}</code>{c.err && <div className="bad small-text">{c.err}</div>}</td>
                <td className={"num" + (c.status === 0 || c.status >= 400 ? " bad" : "")}>{c.status || "sieć"}</td>
                <td className="num">{c.ms} ms</td>
                <td className="num">{bytes(c.bytes)}</td>
              </tr>
            ))}</tbody>
          </table>
          {recent.length === 0 && <p className="muted">jeszcze nic (od startu serwera).</p>}
        </div>
      </section>

      <div className="cols">
        <section>
          <h2>urządzenia</h2>
          <table>
            <thead><tr><th>nazwa</th><th>stan</th><th>widziane</th><th>przebieg</th></tr></thead>
            <tbody>{d.devices.map((x) => (
              <tr key={x.id}><td>{x.name}<div className="muted small-text">{x.model} · <code>{x.id}</code></div></td><td>{x.state}{x.scheduled ? " ⏰" : ""}</td><td>{t(x.last_seen)}</td><td><code>{x.ride || "–"}</code></td></tr>
            ))}</tbody>
          </table>
        </section>
        <section>
          <h2>konfiguracja</h2>
          <pre className="config">{JSON.stringify(d.config, null, 2)}</pre>
          <h3>zadania cykliczne</h3>
          <table><tbody>{d.cron.map((j) => <tr key={j.id}><td><code>{j.id}</code></td><td><code>{j.expr}</code></td></tr>)}</tbody></table>
        </section>
      </div>

      <section>
        <h2>ostrzeżenia i błędy (logi PocketBase)</h2>
        {(d.logs ?? []).length === 0 ? <p className="muted">brak - czysto.</p> : (
          <div className="table-wrap tall">
            <table>
              <thead><tr><th>kiedy</th><th>poziom</th><th>komunikat</th></tr></thead>
              <tbody>{(d.logs ?? []).map((l) => (
                <tr key={l.id}><td>{t(l.created)}</td><td className={l.level >= 8 ? "bad" : ""}>{LEVELS[l.level] ?? l.level}</td>
                  <td>{l.message}<div className="muted small-text">{shortData(l.data)}</div></td></tr>
              ))}</tbody>
            </table>
          </div>
        )}
      </section>
      <p className="muted">zapytania z TomTom liczą się do darmowego limitu dobowego ({d.limits.tomtom} zwykłych, {d.limits["tomtom-tiles"]} kafelków) – przy końcówce serwer sam przechodzi na model ruchu.</p>
    </div>
  )
}

function shortData(d: Record<string, unknown>) {
  const pick = ["method", "url", "status", "error", "details"].filter((k) => d?.[k] !== undefined && d[k] !== "")
  return pick.map((k) => `${k}: ${typeof d[k] === "object" ? JSON.stringify(d[k]) : String(d[k])}`).join(" · ")
}

function Tile({ label, value, sub }: { label: string; value: string; sub?: string }) {
  return <div className="tile"><div className="muted">{label}</div><div className="tile-value">{value}</div>{sub && <div className="muted small-text">{sub}</div>}</div>
}

function Quota({ used, limit }: { used: number; limit: number }) {
  const f = Math.min(1, used / limit)
  const state = f > 0.9 ? "critical" : f > 0.7 ? "warning" : "good"
  return (
    <div className="quota" title={`${used} z ${limit} na dziś`}>
      <div className="quota-bar"><div className={"quota-fill " + state} style={{ width: `${Math.max(f * 100, used ? 2 : 0)}%` }} /></div>
      <small>{Math.round(f * 100)}% z {limit.toLocaleString("pl-PL")}{state !== "good" ? (state === "critical" ? " ⛔" : " ⚠") : ""}</small>
    </div>
  )
}

/** słupki dzienne: zapytania do usług, warstwami (kolor = usługa), z podpowiedzią i widokiem tabeli. */
function History({ history }: { history: DevData["history"] }) {
  const [hover, setHover] = useState<number | null>(null)
  const [table, setTable] = useState(false)
  // rysujemy w prawdziwej szerokości - inaczej napisy na osiach rosną razem z wykresem
  const wrap = useRef<HTMLDivElement>(null)
  const [W, setW] = useState(760)
  useEffect(() => {
    const el = wrap.current
    if (!el) return
    const ro = new ResizeObserver(() => setW(Math.max(300, el.clientWidth)))
    ro.observe(el)
    return () => ro.disconnect()
  }, [table])
  const days = useMemo(() => {
    const out: { day: string; parts: { s: string; n: number }[]; total: number }[] = []
    const byDay = new Map(history.map((h) => [h.day, h.services ?? {}]))
    for (let i = 29; i >= 0; i--) {
      const dt = new Date(); dt.setDate(dt.getDate() - i)
      const key = dt.toLocaleDateString("sv-SE") // RRRR-MM-DD
      const sv = byDay.get(key) ?? {}
      const parts = Object.entries(sv).map(([s, c]) => ({ s, n: c.requests })).filter((p) => p.n > 0)
        .sort((a, b) => (SERVICES.indexOf(a.s) + 99) % 99 - (SERVICES.indexOf(b.s) + 99) % 99)
      out.push({ day: key, parts, total: parts.reduce((a, p) => a + p.n, 0) })
    }
    return out
  }, [history])
  const present = SERVICES.filter((s) => days.some((d) => d.parts.some((p) => p.s === s)))
  const max = Math.max(1, ...days.map((d) => d.total))
  const H = 200, padL = 40, padB = 22, bw = (W - padL) / days.length
  const ticks = [0, Math.round(max / 2), max]

  if (table) return (
    <>
      <button className="small" onClick={() => setTable(false)}>wykres</button>
      <div className="table-wrap"><table>
        <thead><tr><th>dzień</th>{present.map((s) => <th key={s}>{s}</th>)}<th>razem</th></tr></thead>
        <tbody>{days.filter((d) => d.total).map((d) => <tr key={d.day}><td>{d.day}</td>{present.map((s) => <td key={s} className="num">{d.parts.find((p) => p.s === s)?.n ?? 0}</td>)}<td className="num">{d.total}</td></tr>)}</tbody>
      </table></div>
    </>
  )
  return (
    <div className="history" ref={wrap}>
      <div className="legend">
        {present.map((s) => <span key={s}><span className="dot" style={{ background: color(s) }} />{s}</span>)}
        <button className="small" onClick={() => setTable(true)}>tabela</button>
      </div>
      {present.length === 0 ? <p className="muted">na razie brak danych - liczniki zapisują się co minutę.</p> : (
        <div className="chart-wrap">
          <svg width={W} height={H} viewBox={`0 0 ${W} ${H}`} role="img" aria-label="zapytania do usług dziennie, 30 dni" onMouseLeave={() => setHover(null)}>
            {ticks.map((v) => { const y = H - padB - (v / max) * (H - padB - 8); return <g key={v}><line x1={padL} x2={W} y1={y} y2={y} className="grid" /><text x={padL - 6} y={y + 4} className="axis" textAnchor="end">{v}</text></g> })}
            {days.map((d, i) => {
              let y = H - padB
              const x = padL + i * bw + 2
              return (
                <g key={d.day} onMouseEnter={() => setHover(i)}>
                  <rect x={padL + i * bw} y={0} width={bw} height={H - padB} fill="transparent" />
                  {d.parts.map((p, k) => {
                    const h = (p.n / max) * (H - padB - 8)
                    y -= h
                    const top = k === d.parts.length - 1
                    return <rect key={p.s} x={x} y={y + (k ? 0 : 0)} width={bw - 4} height={Math.max(0, h - (k ? 2 : 0))} rx={top ? 3 : 0} fill={color(p.s)} opacity={hover === null || hover === i ? 1 : 0.45} />
                  })}
                  {(i % 5 === 0 || i === days.length - 1) && <text x={i === days.length - 1 ? x + bw - 4 : x + (bw - 4) / 2} y={H - 6} className="axis" textAnchor={i === days.length - 1 ? "end" : "middle"}>{d.day.slice(5).replace("-", ".")}</text>}
                </g>
              )
            })}
          </svg>
          {hover !== null && days[hover].total > 0 && (
            <div className="tip" style={{ left: Math.min(W - 90, Math.max(90, padL + hover * bw + bw / 2)) }}>
              <b>{days[hover].day}</b> · razem {days[hover].total}
              {days[hover].parts.map((p) => <div key={p.s}><span className="dot" style={{ background: color(p.s) }} />{p.s}: {p.n}</div>)}
            </div>
          )}
        </div>
      )}
    </div>
  )
}
