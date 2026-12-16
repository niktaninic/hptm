// map styles (dark, light) from @protomaps/basemaps → dist/map/style-*.json.
// the server swaps {{BASE_URL}} for its own address and the "protomaps" source for versioned tiles
// (GET /map/style/dark.json), so the same file works everywhere.
import { mkdirSync, writeFileSync } from "node:fs"
import { layers, namedFlavor } from "@protomaps/basemaps"

mkdirSync("dist/map", { recursive: true })

// dark map for the "tachograph" look: warm graphite instead of cold grey, roads like asphalt, the yellow route has to pop
const warmDark = {
  ...namedFlavor("dark"),
  background: "#11120e", earth: "#161712", water: "#0f1a1f", ocean_label: "#4f6670",
  park_a: "#171d14", park_b: "#182015", wood_a: "#161c13", wood_b: "#161c13", scrub_a: "#191b14", scrub_b: "#191b14",
  buildings: "#0f100c", pedestrian: "#191a15", industrial: "#1a1a15", hospital: "#1c1a16", school: "#1c1a16", military: "#1c1a16",
  minor_service: "#24251e", minor_a: "#2c2d25", minor_b: "#26271f", link: "#34342a", other: "#24251e",
  major: "#37372c", major_casing_early: "#11120e", major_casing_late: "#11120e",
  highway: "#4a4734", highway_casing_early: "#11120e", highway_casing_late: "#11120e",
  bridges_major: "#37372c", bridges_highway: "#4a4734", bridges_minor: "#2c2d25", bridges_link: "#34342a",
  tunnel_major: "#26261e", tunnel_highway: "#2e2c22", tunnel_minor: "#1f201a", tunnel_link: "#26261e",
  railway: "#2c2b26", boundaries: "#5d594b",
  roads_label_minor: "#6c6858", roads_label_minor_halo: "#11120e", roads_label_major: "#8a8572", roads_label_major_halo: "#11120e",
  city_label: "#b4ad98", city_label_halo: "#11120e", subplace_label: "#6c6858", subplace_label_halo: "#11120e",
  state_label: "#4a4739", state_label_halo: "#11120e", country_label: "#7d7867", address_label: "#5d594b", address_label_halo: "#11120e",
  landcover: { ...namedFlavor("dark").landcover, forest: "rgba(23, 31, 20, 1)", farmland: "rgba(24, 26, 19, 1)", grassland: "rgba(25, 30, 20, 1)", urban_area: "rgba(26, 26, 21, 1)" },
}
for (const flavor of ["dark", "light"]) {
  const style = {
    version: 8,
    name: `HPTM ${flavor}`,
    glyphs: "{{BASE_URL}}/map/assets/fonts/{fontstack}/{range}.pbf",
    sprite: `{{BASE_URL}}/map/assets/sprites/v4/${flavor}`,
    sources: {
      protomaps: {
        type: "vector",
        tiles: ["{{BASE_URL}}/map/tiles/latest/{z}/{x}/{y}.mvt"], // the server puts in the version, zooms and bounds
        attribution: '<a href="https://protomaps.com">Protomaps</a> © <a href="https://openstreetmap.org/copyright">OpenStreetMap</a>',
      },
    },
    layers: layers("protomaps", flavor === "dark" ? warmDark : namedFlavor(flavor), { lang: "pl" }),
  }
  writeFileSync(`dist/map/style-${flavor}.json`, JSON.stringify(style))
}
console.log("style mapy: dist/map/style-{dark,light}.json")
