// ikony panelu: kreska 1.75 px, siatka 24 px, kolor z tekstu (currentColor). zamiast emoji - wyglądają tak samo wszędzie.
import type { ReactNode } from "react"

const I = ({ children, size = 18 }: { children: ReactNode; size?: number }) => (
  <svg className="ic" width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={1.75} strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    {children}
  </svg>
)

export const IconSun = () => <I><circle cx="12" cy="12" r="4" /><path d="M12 2v2M12 20v2M4.9 4.9l1.4 1.4M17.7 17.7l1.4 1.4M2 12h2M20 12h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4" /></I>
export const IconMoon = () => <I><path d="M20 14.5A8 8 0 1 1 9.5 4a6.5 6.5 0 0 0 10.5 10.5z" /></I>
export const IconTraffic = () => <I><rect x="8" y="2.5" width="8" height="19" rx="2" /><circle cx="12" cy="7" r="1.4" /><circle cx="12" cy="12" r="1.4" /><circle cx="12" cy="17" r="1.4" /></I>
export const IconSigns = () => <I><path d="M12 3l9 16H3z" /><path d="M12 10v4M12 17h.01" /></I>
export const IconPlus = () => <I><path d="M12 5v14M5 12h14" /></I>
export const IconSwap = () => <I><path d="M7 4v16M7 4L4 7M7 4l3 3M17 20V4M17 20l-3-3M17 20l3-3" /></I>
export const IconX = () => <I size={16}><path d="M6 6l12 12M18 6L6 18" /></I>
export const IconPause = () => <I><path d="M9 5v14M15 5v14" /></I>
export const IconPlay = () => <I><path d="M7 4.5v15l12-7.5z" /></I>
export const IconStop = () => <I><rect x="6" y="6" width="12" height="12" rx="1" /></I>
export const IconFuel = () => <I><path d="M4 21V5a2 2 0 0 1 2-2h6a2 2 0 0 1 2 2v16M3 21h12M4 10h10M14 8l3 2v7a1.5 1.5 0 0 0 3 0V8l-3-3" /></I>
export const IconCoffee = () => <I><path d="M4 9h12v5a5 5 0 0 1-5 5H9a5 5 0 0 1-5-5zM16 10h1.5a2.5 2.5 0 0 1 0 5H16M8 3v3M12 3v3" /></I>
export const IconClock = () => <I><circle cx="12" cy="12" r="9" /><path d="M12 7v5l3 2" /></I>
export const IconTrash = () => <I size={16}><path d="M4 7h16M9 7V4h6v3M6 7l1 13h10l1-13" /></I>
export const IconCode = () => <I size={16}><path d="M8 7l-5 5 5 5M16 7l5 5-5 5" /></I>
export const IconOut = () => <I size={16}><path d="M14 4h5v16h-5M10 8l-4 4 4 4M6 12h10" /></I>
export const IconPhone = () => <I><rect x="7" y="2.5" width="10" height="19" rx="2" /><path d="M11 18.5h2" /></I>
export const IconArrow = () => <I><path d="M5 12h14M13 6l6 6-6 6" /></I>
export const IconSave = () => <I><path d="M6 3h10l4 4v14H4V3zM8 3v5h7V3M8 21v-7h8v7" /></I>
export const IconSettings = () => <I><path d="M4 6h10M18 6h2M4 12h4M12 12h8M4 18h12M20 18h0" /><circle cx="16" cy="6" r="2" /><circle cx="10" cy="12" r="2" /><circle cx="18" cy="18" r="2" /></I>
