// every t("…") in src needs an english entry in src/en.ts - the build fails otherwise.
// `node scripts/i18n-check.mjs --list` prints the keys that are missing.
import { readFileSync, readdirSync } from "node:fs"

const src = new URL("../src/", import.meta.url)
const keys = new Set()
for (const f of readdirSync(src).filter((f) => /\.tsx?$/.test(f) && f !== "en.ts" && f !== "i18n.ts")) {
  const s = readFileSync(new URL(f, src), "utf8")
  for (const m of s.matchAll(/(?<![\w.])t\(/g)) {
    // first argument: up to the top-level comma or the closing paren
    let i = m.index + 2, depth = 0, arg = ""
    for (; i < s.length; i++) {
      const c = s[i]
      if (c === '"') { const end = s.indexOf('"', i + 1); arg += s.slice(i, end + 1); i = end; continue }
      if (c === "(" || c === "{" || c === "[") depth++
      if (c === ")" || c === "}" || c === "]") { if (depth === 0) break; depth-- }
      if (c === "," && depth === 0) break
      arg += c
    }
    // skip comparisons like theme === "dark" ? ... - only the texts themselves are keys
    for (const lit of arg.matchAll(/"([^"]*)"/g)) if (!/[=!]==\s*$/.test(arg.slice(0, lit.index))) keys.add(lit[1])
  }
}
const en = readFileSync(new URL("en.ts", src), "utf8")
const missing = [...keys].filter((k) => !en.includes(JSON.stringify(k) + ":"))
if (process.argv.includes("--list")) console.log(JSON.stringify(missing, null, 1))
else if (missing.length) { console.error(`i18n: ${missing.length} texts without english:\n` + missing.join("\n")); process.exit(1) }
else console.log(`i18n: ${keys.size} texts, all translated`)
