import { defineConfig } from "vite"
import react from "@vitejs/plugin-react"

// panel jest serwowany przez sam serwer HPTM (pb_public), więc API jest pod tym samym adresem.
// w dev: /api i /map idą na serwer z PB_DEV_URL (domyślnie lokalny na 8090)
export default defineConfig({
  plugins: [react()],
  worker: { format: "es" }, // worker MapLibre to moduł ES
  // MapLibre i React osobno: zmiana w panelu nie unieważnia w cache przeglądarki ~1 MB biblioteki mapy
  build: {
    rollupOptions: {
      output: { manualChunks: (id) => (id.includes("maplibre-gl") ? "maplibre" : id.includes("node_modules/react") ? "react" : undefined) },
    },
  },
  server: { host: "0.0.0.0", proxy: Object.fromEntries(["/api", "/map"].map((p) => [p, { target: process.env.PB_DEV_URL || "http://localhost:8090", changeOrigin: true }])) },
})
