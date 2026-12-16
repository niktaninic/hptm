import { defineConfig } from "vite"
import react from "@vitejs/plugin-react"

// the panel is served by the HPTM server itself (pb_public), so the API is on the same address.
// in dev: /api and /map go to the server at PB_DEV_URL (local on 8090 by default)
export default defineConfig({
  plugins: [react()],
  worker: { format: "es" }, // the MapLibre worker is an ES module
  // MapLibre and React separately: a panel change doesn't invalidate ~1 MB of map library in the browser cache
  build: {
    rollupOptions: {
      output: { manualChunks: (id) => (id.includes("maplibre-gl") ? "maplibre" : id.includes("node_modules/react") ? "react" : undefined) },
    },
  },
  server: { host: "0.0.0.0", proxy: Object.fromEntries(["/api", "/map"].map((p) => [p, { target: process.env.PB_DEV_URL || "http://localhost:8090", changeOrigin: true }])) },
})
