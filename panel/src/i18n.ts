// two languages, polish is the source: t("polish text") → english from EN, or the polish text when missing.
// {name} placeholders get filled from vars. switching reloads the page - simpler than threading a context everywhere.
import { EN } from "./en"

export type Lang = "pl" | "en"

const saved = localStorage.getItem("hptm.lang")
export const lang: Lang = saved === "pl" || saved === "en" ? saved : navigator.language.toLowerCase().startsWith("pl") ? "pl" : "en"
export const locale = lang === "pl" ? "pl-PL" : "en-GB"
document.documentElement.lang = lang

export function setLang(l: Lang) {
  localStorage.setItem("hptm.lang", l)
  location.reload()
}

export function t(pl: string, vars?: Record<string, string | number>) {
  let s = lang === "en" ? EN[pl] ?? pl : pl
  if (vars) for (const [k, v] of Object.entries(vars)) s = s.replaceAll(`{${k}}`, String(v))
  return s
}
