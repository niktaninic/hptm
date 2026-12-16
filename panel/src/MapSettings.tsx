// which map the server keeps: none (CARTO tiles from outside), one country, or a custom box.
// the setting lives on the server (data volume), not in the browser - it's the same for the panel and every phone.
import { useEffect, useMemo, useState } from "react"
import { pb } from "./api"
import { lang, t } from "./i18n"

type MapConfig = { mode: "off" | "country" | "bbox"; country?: string; bbox?: string }
type MapStatus = {
  available: boolean; updating: boolean; error: string; config: MapConfig; region: string
  version: { build: string; size: number; region?: string }
}
type Countries = Record<string, { name: string; bbox: [number, number, number, number] }>

// Poland (~43 "flat" square degrees with the margin) came out at 4.6 GB - good enough for a ballpark
const BYTES_PER_DEG2 = 4.6e9 / 43
const MARGIN = 0.3

const area = ([w, s, e, n]: number[]) => (e - w) * (n - s) * Math.cos((((s + n) / 2) * Math.PI) / 180)
const gb = (b: number) => (b >= 1e9 ? `${(b / 1e9).toFixed(1)} GB` : `${Math.max(1, Math.round(b / 1e6))} MB`)

export function MapSettings() {
  const [st, setSt] = useState<MapStatus | null>(null)
  const [countries, setCountries] = useState<Countries | null>(null)
  const [draft, setDraft] = useState<MapConfig | null>(null)
  const [err, setErr] = useState("")

  const load = () => pb.send<MapStatus>("/api/hptm/map", {}).then((s) => { setSt(s); setDraft((d) => d ?? s.config) }).catch(() => {})
  useEffect(() => { load() }, [])
  // while downloading, poll the status
  useEffect(() => {
    if (!st?.updating) return
    const id = setInterval(load, 5000)
    return () => clearInterval(id)
  }, [st?.updating])
  useEffect(() => {
    if (draft?.mode === "country" && !countries) pb.send<Countries>("/api/hptm/map/countries", {}).then(setCountries).catch(() => {})
  }, [draft?.mode, countries])

  const names = useMemo(() => {
    if (!countries) return []
    const dn = new Intl.DisplayNames([lang], { type: "region" })
    const label = (code: string) => { try { return dn.of(code) ?? countries[code].name } catch { return countries[code].name } }
    return Object.keys(countries).map((code) => ({ code, label: label(code) })).sort((a, b) => a.label.localeCompare(b.label, lang))
  }, [countries])

  if (!st || !draft) return null

  const estimate = (() => {
    if (draft.mode === "country" && countries?.[draft.country ?? ""]) {
      const [w, s, e, n] = countries[draft.country!].bbox
      return area([w - MARGIN, s - MARGIN, e + MARGIN, n + MARGIN]) * BYTES_PER_DEG2
    }
    if (draft.mode === "bbox") {
      const b = (draft.bbox ?? "").split(",").map(Number)
      if (b.length === 4 && b.every(Number.isFinite) && b[2] > b[0] && b[3] > b[1]) return area(b) * BYTES_PER_DEG2
    }
    return 0
  })()
  const changed = JSON.stringify(draft) !== JSON.stringify(st.config)

  const save = async () => {
    setErr("")
    if (draft.mode === "off" && st.available && !confirm(t("wyłączyć mapę? plik ({size}) zostanie usunięty, a mapa będzie z CARTO.", { size: gb(st.version.size) }))) return
    if (estimate > 20e9 && !confirm(t("to będzie ok. {size} - na pewno?", { size: gb(estimate) }))) return
    try {
      const s = await pb.send<MapStatus>("/api/hptm/map/config", { method: "POST", body: draft })
      setSt(s); setDraft(s.config)
      // give the download a moment to start, then follow it
      setTimeout(load, 1500)
    } catch (e) {
      setErr((e as { response?: { message?: string } }).response?.message ?? String(e))
    }
  }

  const status = st.updating
    ? t("pobiera się...")
    : st.available
      ? t("pobrana: {size} · build {build}", { size: gb(st.version.size), build: st.version.build.replace(".pmtiles", "") })
      : st.config.mode === "off" ? t("nie pobrana - tło z CARTO (OpenStreetMap)") : t("jeszcze nie ma - tło z CARTO")

  return (
    <div className="set-row map-settings">
      <span>{t("mapa serwera")}</span>
      <span className="map-pick">
        <span className="seg">
          {([["off", t("bez mapy")], ["country", t("kraj")], ["bbox", t("obszar")]] as const).map(([m, label]) => (
            <button key={m} className={draft.mode === m ? "active" : ""} onClick={() => setDraft({ mode: m, country: m === "country" ? draft.country ?? "PL" : undefined, bbox: m === "bbox" ? draft.bbox ?? st.region : undefined })}>{label}</button>
          ))}
        </span>
        {draft.mode === "country" && (
          <select value={draft.country ?? "PL"} onChange={(e) => setDraft({ mode: "country", country: e.target.value })}>
            {!names.length && <option value={draft.country ?? "PL"}>{draft.country ?? "PL"}</option>}
            {names.map((c) => <option key={c.code} value={c.code}>{c.label}</option>)}
          </select>
        )}
        {draft.mode === "bbox" && (
          <input className="mono" value={draft.bbox ?? ""} placeholder="minLon,minLat,maxLon,maxLat" onChange={(e) => setDraft({ mode: "bbox", bbox: e.target.value })} />
        )}
        <small className="muted">
          {status}
          {st.error && <span className="bad"> · {st.error}</span>}
          {changed && estimate > 0 && <> · {t("nowa: ok. {size}", { size: gb(estimate) })}</>}
        </small>
        {changed && <button className="small primary" onClick={save}>{draft.mode === "off" ? t("wyłącz mapę") : t("pobierz")}</button>}
        {err && <small className="bad">{err}</small>}
      </span>
    </div>
  )
}
