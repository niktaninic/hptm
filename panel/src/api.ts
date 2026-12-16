import PocketBase, { type RecordModel } from "pocketbase"
import { lang, locale, t } from "./i18n"

export const pb = new PocketBase(window.location.origin)
pb.autoCancellation(false)
// server messages in the panel's language
pb.beforeSend = (url, options) => {
  options.headers = { ...(options.headers as Record<string, string>), "Accept-Language": lang }
  return { url, options }
}

export type SpeedRange = { from: number; to: number }
/** route point; stop_s - stop at this place (s), kind - fuel / break / stop. */
export type Place = { name: string; description?: string; lat: number; lon: number; stop_s?: number; kind?: string }
export type Station = { name: string; brand?: string; lat: number; lon: number; km: number; off: number }
export type Summary = { length_m: number; duration_s: number; vmax_kmh: number; avg_kmh: number; stops: number; source: string; traffic?: number; overtakes?: number }
/** [km, km/h, limit] - speed chart */
export type SpeedPoint = [number, number, number]
export type RideResult = { id: string; name: string; summary: Summary; line: [number, number][]; departure?: string; live?: boolean; speed?: SpeedPoint[] }
export type SignalRule = { lat: number; lon: number; stop_s: number }
export type Preset = { id: string; name: string; base: string; classes: Record<string, SpeedRange> }
export type Recorded = { id: string; name: string; summary: Summary; created: string }
export type Profiles = { profiles: Record<string, { name: string; classes: Record<string, SpeedRange> }>; classes: string[]; features?: { traffic?: boolean; fuel?: boolean; poi?: boolean } }
export type RouteSettings = { profile: string; classes?: Record<string, SpeedRange> | null; loop: boolean; round_trip: boolean }
export type RideRequest = { points: Place[]; profile: string; classes?: Record<string, SpeedRange>; loop: boolean; round_trip: boolean; departure?: string; signals?: SignalRule[]; green_wave?: boolean }
export type Scheduled = { ride: string; at: string; rate?: number }

export type Position = { lat: number; lon: number; v: number; heading: number; progress: number; rate: number }
export interface Device extends RecordModel {
  name: string
  /** my phone - sees every route, profile and ride; someone else's only its own */
  trusted?: boolean
  model: string
  state: string
  ride: string
  position: Position | null
  command: { seq: number; action: string; ride?: string; rate?: number } | null
  scheduled: Scheduled | null
  last_seen: string
}
export interface SavedRoute extends RecordModel {
  name: string
  points: Place[]
  settings: RouteSettings
}
export type Command = { action: "drive" | "pause" | "resume" | "rate" | "stop"; ride?: string; rate?: number; from_s?: number }
/** ride from the db - without samples (those are for the phone only). */
export interface RideInfo extends RecordModel { name: string; summary: Summary; line: [number, number][]; speed?: SpeedPoint[] }

/** display names - keys in the API and db are english. */
export const PROFILE_LABELS: Record<string, string> = { calm: t("spokojny"), normal: t("normalny"), crazy: t("wariat") }
export const CLASS_LABELS: Record<string, string> = {
  city: t("miasto"), residential: t("osiedle"), local: t("lokalna"), national: t("krajowa"), expressway: t("ekspresowa"), motorway: t("autostrada"),
}
export const STATE_LABELS: Record<string, string> = {
  driving: t("jedzie"), paused: t("pauza"), waiting: t("czeka"), stopped: t("stoi"), arrived: t("na miejscu"), new: t("nowe"), error: t("błąd"),
}

export const search = (q: string) =>
  pb.send<{ results: Place[] }>("/api/hptm/search", { query: { q } }).then((r) => r.results)
export const fetchProfiles = () => pb.send<Profiles>("/api/hptm/profiles", {})
export const computeRide = (r: RideRequest) => pb.send<RideResult>("/api/hptm/rides", { method: "POST", body: r })
export const reverse = (lat: number, lon: number) => pb.send<Place>("/api/hptm/reverse", { query: { lat, lon } })
export const fetchRideInfo = (id: string) => pb.collection("rides").getOne<RideInfo>(id, { fields: "id,name,summary,line,speed" })
export const fetchRecorded = () => pb.collection("rides").getFullList<Recorded>({ filter: "recorded = true", sort: "-created", fields: "id,name,summary,created" })
export const fetchPresets = () => pb.collection("presets").getFullList<Preset>({ sort: "name" })
export const fetchStations = (rideId: string) => pb.send<{ stations: Station[] }>(`/api/hptm/rides/${rideId}/fuel`, {}).then((r) => r.stations)
export const fetchPOI = (rideId: string) =>
  pb.send<{ poi: import("./signs").POI[]; counts: Record<string, number> }>(`/api/hptm/rides/${rideId}/poi`, {})
/** trusted: my phone (sees everything) or someone else's (only its own) */
export const createPairing = (trusted: boolean) => pb.send<{ code: string; expires: string; link: string }>("/api/hptm/pairing", { method: "POST", body: { trusted } })
export const sendCommand = (id: string, c: Command) =>
  pb.send(`/api/hptm/devices/${id}/command`, { method: "POST", body: c })

export const schedule = (id: string, s: Scheduled) => pb.send(`/api/hptm/devices/${id}/schedule`, { method: "POST", body: s })
export const cancelSchedule = (id: string) => pb.send(`/api/hptm/devices/${id}/schedule`, { method: "DELETE" })

/** how busy the route is (0...1), in words. */
export const trafficLabel = (l: number) => t(l < 0.2 ? "pusto" : l < 0.4 ? "zwyczajnie" : l < 0.6 ? "tłoczno" : l < 0.8 ? "duży ruch" : "korki")

/** "today 7:30" / "tomorrow 7:30" / "fri 18.12 7:30" */
export const when = (d: Date) => {
  const day = (x: Date) => new Date(x.getFullYear(), x.getMonth(), x.getDate()).getTime()
  const diff = Math.round((day(d) - day(new Date())) / 86400000)
  const prefix = diff === 0 ? t("dziś") : diff === 1 ? t("jutro") : d.toLocaleDateString(locale, { weekday: "short", day: "numeric", month: "numeric" })
  return `${prefix} ${clock(d)}`
}

export const km = (m: number) => (m >= 10000 ? `${Math.round(m / 1000)} km` : `${(m / 1000).toFixed(1)} km`)
export const duration = (s: number) => {
  const m = Math.round(s / 60)
  return m >= 60 ? `${Math.floor(m / 60)} h ${m % 60} min` : `${m} min`
}
export const ago = (d: string) => {
  if (!d) return t("nigdy")
  const s = (Date.now() - new Date(d.replace(" ", "T")).getTime()) / 1000
  if (s < 60) return t("przed chwilą")
  if (s < 3600) return t("{n} min temu", { n: Math.round(s / 60) })
  if (s < 86400) return t("{n} h temu", { n: Math.round(s / 3600) })
  return t("{n} dni temu", { n: Math.round(s / 86400) })
}

export const clock = (d: Date) => d.toLocaleTimeString(locale, { hour: "2-digit", minute: "2-digit" })

/** distance in metres (equirectangular approximation - good enough for line segments). */
export function dist(a: [number, number], b: [number, number]) {
  const k = Math.PI / 180
  const x = (b[1] - a[1]) * k * Math.cos(((a[0] + b[0]) / 2) * k)
  const y = (b[0] - a[0]) * k
  return 6371000 * Math.hypot(x, y)
}

/**
 * splits the route line where the phone is: driven / left (and how many metres are left).
 * looks for the nearest segment, but only around where progress (time) says it should roughly be -
 * otherwise a round trip or a loop would snap to the wrong pass over the same road.
 */
export function splitLine(line: [number, number][], pos: [number, number], progress: number) {
  const cum = [0]
  for (let i = 1; i < line.length; i++) cum.push(cum[i - 1] + dist(line[i - 1], line[i]))
  const total = cum[cum.length - 1]
  const expected = Math.min(1, Math.max(0, progress)) * total
  const windowed = progress >= 0 // progress < 0 → search the whole line
  let best = 0, bestD = Infinity, bestF = 0
  for (let i = 0; i < line.length - 1; i++) {
    if (windowed && Math.abs(cum[i] - expected) > total * 0.25 + 2000 && Math.abs(cum[i + 1] - expected) > total * 0.25 + 2000) continue
    const a = line[i], b = line[i + 1]
    // project the point onto the segment in a local frame
    const kx = Math.cos((a[0] * Math.PI) / 180)
    const bx = (b[1] - a[1]) * kx, by = b[0] - a[0]
    const px = (pos[1] - a[1]) * kx, py = pos[0] - a[0]
    const l2 = bx * bx + by * by
    const f = l2 > 0 ? Math.max(0, Math.min(1, (px * bx + py * by) / l2)) : 0
    const d = Math.hypot(px - f * bx, py - f * by)
    if (d < bestD) { bestD = d; best = i; bestF = f }
  }
  const a = line[best], b = line[best + 1] ?? a
  const cut: [number, number] = [a[0] + (b[0] - a[0]) * bestF, a[1] + (b[1] - a[1]) * bestF]
  const doneM = cum[best] + (cum[best + 1] - cum[best] || 0) * bestF
  return { done: [...line.slice(0, best + 1), cut], rest: [cut, ...line.slice(best + 1)], remainingM: Math.max(0, total - doneM), totalM: total }
}

/** how many metres from the start along the line a point lies (nearest place on the route). */
export const along = (line: [number, number][], p: { lat: number; lon: number }) => {
  const sp = splitLine(line, [p.lat, p.lon], -1)
  return sp.totalM - sp.remainingM
}
export const STOP_ICONS: Record<string, string> = { fuel: "⛽", break: "☕", stop: "⏸" }
