// znaki przy trasie (z OSM): rysowane raz na canvasie - te same obrazki idą na mapę (addImage) i do listy (data URL).
export type POIKind = "signal" | "stop" | "give_way" | "crossing" | "rail" | "camera"
export type POI = { kind: POIKind; lat: number; lon: number; km: number; maxspeed?: string }

export const POI_LABELS: Record<POIKind, string> = {
  signal: "sygnalizacja",
  stop: "STOP",
  give_way: "ustąp pierwszeństwa",
  crossing: "przejście dla pieszych",
  rail: "przejazd kolejowy",
  camera: "fotoradar",
}
export const POI_ORDER: POIKind[] = ["signal", "stop", "give_way", "rail", "camera", "crossing"]

const S = 48 // px obrazka (na mapie pixelRatio 2 → 24 px)

function draw(kind: POIKind): HTMLCanvasElement {
  const c = document.createElement("canvas")
  c.width = c.height = S
  const g = c.getContext("2d")!
  const k = S / 24
  g.scale(k, k)
  g.lineJoin = "round"
  switch (kind) {
    case "signal": { // sygnalizator: ciemna obudowa, trzy światła
      g.fillStyle = "#0e0f0c"; g.strokeStyle = "#ece7d8"; g.lineWidth = 1.2
      g.beginPath(); g.roundRect(7, 1.5, 10, 21, 2.5); g.fill(); g.stroke()
      for (const [y, col] of [[6, "#ff4b3a"], [12, "#ffc61a"], [18, "#58d36a"]] as const) {
        g.fillStyle = col; g.beginPath(); g.arc(12, y, 2.6, 0, Math.PI * 2); g.fill()
      }
      break
    }
    case "stop": { // ośmiokąt
      g.fillStyle = "#d9251d"; g.strokeStyle = "#fff"; g.lineWidth = 1.4
      g.beginPath()
      for (let i = 0; i < 8; i++) { const a = Math.PI / 8 + (i * Math.PI) / 4; g.lineTo(12 + 10.5 * Math.cos(a), 12 + 10.5 * Math.sin(a)) }
      g.closePath(); g.fill(); g.stroke()
      g.fillStyle = "#fff"; g.font = "bold 6.4px sans-serif"; g.textAlign = "center"; g.textBaseline = "middle"; g.fillText("STOP", 12, 12.4)
      break
    }
    case "give_way": { // odwrócony trójkąt
      g.fillStyle = "#fff"; g.strokeStyle = "#d9251d"; g.lineWidth = 2.6
      g.beginPath(); g.moveTo(2.5, 4); g.lineTo(21.5, 4); g.lineTo(12, 21); g.closePath(); g.fill(); g.stroke()
      break
    }
    case "crossing": { // niebieski kwadrat z „zebrą”
      g.fillStyle = "#1d5fd1"; g.strokeStyle = "#fff"; g.lineWidth = 1.2
      g.beginPath(); g.roundRect(2, 2, 20, 20, 2); g.fill(); g.stroke()
      g.fillStyle = "#fff"
      for (let i = 0; i < 4; i++) g.fillRect(5 + i * 4, 14, 2.4, 5)
      g.beginPath(); g.arc(12, 6.5, 1.8, 0, Math.PI * 2); g.fill()
      g.fillRect(11, 8.6, 2, 4.4)
      break
    }
    case "rail": { // krzyż św. andrzeja
      g.save(); g.translate(12, 12)
      for (const r of [Math.PI / 4, -Math.PI / 4]) {
        g.save(); g.rotate(r)
        g.fillStyle = "#fff"; g.strokeStyle = "#0e0f0c"; g.lineWidth = 0.8
        g.beginPath(); g.rect(-11, -2.6, 22, 5.2); g.fill(); g.stroke()
        g.fillStyle = "#d9251d"; g.fillRect(-11, -2.6, 5, 5.2); g.fillRect(6, -2.6, 5, 5.2)
        g.restore()
      }
      g.restore()
      break
    }
    case "camera": { // fotoradar: żółty kwadrat, obiektyw
      g.fillStyle = "#ffc61a"; g.strokeStyle = "#0e0f0c"; g.lineWidth = 1.4
      g.beginPath(); g.roundRect(2, 4, 20, 16, 2.5); g.fill(); g.stroke()
      g.fillStyle = "#0e0f0c"; g.beginPath(); g.arc(12, 12, 5, 0, Math.PI * 2); g.fill()
      g.fillStyle = "#ffc61a"; g.beginPath(); g.arc(12, 12, 2.2, 0, Math.PI * 2); g.fill()
      g.fillStyle = "#0e0f0c"; g.fillRect(4.5, 6, 3, 2)
      break
    }
  }
  return c
}

const cache = new Map<POIKind, HTMLCanvasElement>()
const canvas = (k: POIKind) => { let c = cache.get(k); if (!c) { c = draw(k); cache.set(k, c) } return c }

/** obrazek do map.addImage (pixelRatio 2). */
export const signImage = (k: POIKind) => canvas(k).getContext("2d")!.getImageData(0, 0, S, S)
/** obrazek do <img>. */
export const signURL = (k: POIKind) => canvas(k).toDataURL()
