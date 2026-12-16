import { useEffect, useRef, useState } from "react"
import type { SpeedPoint } from "./api"
import { t } from "./i18n"

// speed over kilometres: line = how it drives, steps = speed limit (when the map knows it)
// hovering / touching shows km, speed and limit; one y axis, everything in km/h
export function SpeedChart({ data }: { data: SpeedPoint[] }) {
  const wrap = useRef<HTMLDivElement>(null)
  const [w, setW] = useState(380)
  const [hover, setHover] = useState<number | null>(null)
  useEffect(() => {
    const el = wrap.current
    if (!el) return
    const ro = new ResizeObserver(([e]) => setW(Math.max(200, Math.round(e.contentRect.width))))
    ro.observe(el)
    return () => ro.disconnect()
  }, [])
  if (data.length < 2) return null

  const H = 150, L = 30, R = 6, T = 8, B = 20
  const maxKm = data[data.length - 1][0] || 1
  const top = Math.max(60, Math.ceil(Math.max(...data.map((d) => Math.max(d[1], d[2]))) / 20) * 20)
  const x = (km: number) => L + (km / maxKm) * (w - L - R)
  const y = (v: number) => T + (1 - v / top) * (H - T - B)
  const speed = data.map((d, i) => `${i ? "L" : "M"}${x(d[0]).toFixed(1)},${y(d[1]).toFixed(1)}`).join("")
  // limit as steps, with gaps where we don't know it (0)
  let limit = ""
  for (let i = 0; i < data.length; i++) {
    const [km, , lim] = data[i]
    if (!lim) continue
    const prev = data[i - 1]
    limit += prev && prev[2] ? `H${x(km).toFixed(1)}V${y(lim).toFixed(1)}` : `M${x(km).toFixed(1)},${y(lim).toFixed(1)}`
  }
  const ticks = [0, top / 2, top]
  const kmTicks = [0, maxKm / 2, maxKm]
  const h = hover !== null ? data[hover] : null

  const pick = (clientX: number) => {
    const r = wrap.current!.getBoundingClientRect()
    const km = ((clientX - r.left - L) / (w - L - R)) * maxKm
    let best = 0
    for (let i = 1; i < data.length; i++) if (Math.abs(data[i][0] - km) < Math.abs(data[best][0] - km)) best = i
    setHover(best)
  }

  return (
    <div className="speed-chart" ref={wrap}>
      <div className="legend">
        <span><i className="sw-speed" /> {t("prędkość")}</span>
        <span><i className="sw-limit" /> {t("ograniczenie")}</span>
        {h && <span className="mono read">km {h[0].toFixed(1)} · {h[1]} km/h{h[2] ? ` · ${t("limit")} ${h[2]}` : ""}</span>}
      </div>
      <svg width={w} height={H} viewBox={`0 0 ${w} ${H}`}
        onPointerMove={(e) => pick(e.clientX)} onPointerDown={(e) => pick(e.clientX)} onPointerLeave={() => setHover(null)}>
        {ticks.map((v) => <line key={v} className="grid" x1={L} x2={w - R} y1={y(v)} y2={y(v)} />)}
        {ticks.map((v) => <text key={"t" + v} className="axis" x={L - 5} y={y(v) + 4} textAnchor="end">{Math.round(v)}</text>)}
        {kmTicks.map((k, i) => <text key={"k" + i} className="axis" x={x(k)} y={H - 5} textAnchor={i === 0 ? "start" : i === 2 ? "end" : "middle"}>{i === 2 ? `${Math.round(k)} km` : Math.round(k)}</text>)}
        <path d={limit} fill="none" stroke="var(--dim)" strokeWidth={1.5} strokeDasharray="4 3" />
        <path d={speed} fill="none" stroke="var(--accent)" strokeWidth={2} strokeLinejoin="round" />
        {h && <>
          <line x1={x(h[0])} x2={x(h[0])} y1={T} y2={H - B} stroke="var(--ink)" strokeOpacity={0.35} />
          <circle cx={x(h[0])} cy={y(h[1])} r={4} fill="var(--accent)" stroke="var(--bg)" strokeWidth={2} />
        </>}
      </svg>
    </div>
  )
}
