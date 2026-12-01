import type { PieceSetId } from "./pieceArt";

/**
 * Themes are plain data: a set of CSS custom properties plus a piece set.
 * Every component reads tokens, never hex values, so adding a theme (or a
 * seasonal variant) is a data change only. See docs/THEMES.md.
 */
export interface Accent {
  id: string;
  name: string;
  value: string;
  /** Text colour that reads on top of the accent. */
  ink: string;
}

export interface Theme {
  id: string;
  name: string;
  scheme: "dark" | "light";
  pieces: PieceSetId;
  accents: Accent[];
  tokens: Record<string, string>;
}

export const THEMES: Theme[] = [
  {
    id: "night-shift",
    name: "Night Shift",
    scheme: "dark",
    pieces: "cyber",
    accents: [
      { id: "lime", name: "Lime", value: "#C8FF2E", ink: "#07070B" },
      { id: "cyan", name: "Frost", value: "#2EF2FF", ink: "#07070B" },
      { id: "pink", name: "Hot pink", value: "#FF3DA5", ink: "#07070B" },
      { id: "amber", name: "Amber", value: "#FFB020", ink: "#07070B" },
    ],
    tokens: {
      "--bg": "#07070B",
      "--bg-image":
        "linear-gradient(rgba(255,255,255,0.035) 1px, transparent 1px), linear-gradient(90deg, rgba(255,255,255,0.035) 1px, transparent 1px)",
      "--bg-size": "48px 48px",
      "--ink": "#F2F2F7",
      "--muted": "#9C9CB4",
      "--rule": "1.5px solid #2E2E42",
      "--hair": "#22222F",
      "--panel": "rgba(14,14,22,0.85)",
      "--surface": "#14141F",
      "--input-bg": "#10101A",
      "--sq-light": "#2A2A3B",
      "--sq-dark": "#181824",
      "--sq-last-light": "#3A4520",
      "--sq-last-dark": "#2A3316",
      "--sq-selected": "inset 0 0 0 3px var(--accent), inset 0 0 22px var(--accent)",
      "--sq-selected-bg": "transparent",
      "--coord-light": "#7A7A96",
      "--coord-dark": "#5C5C76",
      "--frame-bg": "#0E0E16",
      "--frame-border": "1.5px solid #2E2E42",
      "--frame-shadow": "0 0 80px -20px rgba(139,108,255,0.55)",
      "--legal-bg": "var(--accent)",
      "--legal-radius": "0",
      "--legal-shadow": "0 0 12px var(--accent)",
      "--legal-border": "none",
      "--opp-bg": "transparent",
      "--opp-ink": "var(--ink)",
      "--opp-clock": "#6E6E88",
      "--bar-bg": "var(--accent)",
      "--bar-ink": "var(--accent-ink)",
      "--me-bg": "#14141F",
      "--me-ink": "var(--ink)",
      "--me-shadow": "inset 0 -3px 0 #8B6CFF",
      "--me-clock": "var(--accent)",
      "--me-clock-glow": "0 0 24px color-mix(in srgb, var(--accent) 45%, transparent)",
      "--btn-bg": "transparent",
      "--btn-ink": "var(--ink)",
      "--danger": "#FF6B8A",
      "--live": "var(--accent)",
      "--avatar-bg": "var(--accent)",
      "--avatar-ink": "var(--accent-ink)",
      "--overlay": "rgba(4,4,8,0.72)",
      "--last-move-tag-bg": "#8B6CFF",
      "--last-move-tag-ink": "#FFFFFF",
      "--piece-stroke-width": "1.4",
      "--piece-join": "miter",
      "--piece-w-fill": "#EDEDF5",
      "--piece-w-stroke": "#07070B",
      "--piece-w-detail": "#8B6CFF",
      "--piece-w-filter": "drop-shadow(0 4px 6px rgba(0,0,0,0.6))",
      "--piece-b-fill": "#24173F",
      "--piece-b-stroke": "#A98BFF",
      "--piece-b-detail": "var(--accent)",
      "--piece-b-filter": "drop-shadow(0 0 8px rgba(139,108,255,0.75))",
    },
  },
  {
    id: "pop-block",
    name: "Pop Block",
    scheme: "light",
    pieces: "toon",
    accents: [
      { id: "cobalt", name: "Cobalt", value: "#2340FF", ink: "#FFFFFF" },
      { id: "green", name: "Garden", value: "#1F8A4C", ink: "#FFFFFF" },
      { id: "tomato", name: "Tomato", value: "#E8431F", ink: "#FFFFFF" },
      { id: "grape", name: "Grape", value: "#7A3CFF", ink: "#FFFFFF" },
    ],
    tokens: {
      "--bg": "#F1EEE6",
      "--bg-image": "none",
      "--bg-size": "auto",
      "--ink": "#111111",
      "--muted": "#5A564E",
      "--rule": "2px solid #111111",
      "--hair": "#D9D5CB",
      "--panel": "#FFFFFF",
      "--surface": "#FFFFFF",
      "--input-bg": "#FFFFFF",
      "--sq-light": "#FFFFFF",
      "--sq-dark": "var(--accent)",
      "--sq-last-light": "#FFC21A",
      "--sq-last-dark": "#FFC21A",
      "--sq-selected": "none",
      "--sq-selected-bg": "#FF7AB8",
      "--coord-light": "var(--accent)",
      "--coord-dark": "#FFFFFF",
      "--frame-bg": "#111111",
      "--frame-border": "2px solid #111111",
      "--frame-shadow": "8px 8px 0 #111111",
      "--legal-bg": "#FFFFFF",
      "--legal-radius": "50%",
      "--legal-shadow": "none",
      "--legal-border": "3px solid #111111",
      "--opp-bg": "#FF7AB8",
      "--opp-ink": "#111111",
      "--opp-clock": "#111111",
      "--bar-bg": "#FFC21A",
      "--bar-ink": "#111111",
      "--me-bg": "var(--accent)",
      "--me-ink": "var(--accent-ink)",
      "--me-shadow": "none",
      "--me-clock": "var(--accent-ink)",
      "--me-clock-glow": "none",
      "--btn-bg": "#FFFFFF",
      "--btn-ink": "#111111",
      "--danger": "#B0124F",
      "--live": "#18B85C",
      "--avatar-bg": "#FF7AB8",
      "--avatar-ink": "#111111",
      "--overlay": "rgba(17,17,17,0.55)",
      "--last-move-tag-bg": "#111111",
      "--last-move-tag-ink": "#FFC21A",
      "--piece-stroke-width": "2.4",
      "--piece-join": "round",
      "--piece-w-fill": "#FFFFFF",
      "--piece-w-stroke": "#111111",
      "--piece-w-detail": "var(--accent)",
      "--piece-w-filter": "none",
      "--piece-b-fill": "#111111",
      "--piece-b-stroke": "#111111",
      "--piece-b-detail": "#FFFFFF",
      "--piece-b-filter": "none",
    },
  },
];

/** A season maps onto a theme + accent. Edit this table to restyle the year. */
export interface SeasonRule {
  id: string;
  name: string;
  /** Inclusive month/day start, e.g. [12, 21]. */
  from: [number, number];
  theme: string;
  accent: string;
}

export const SEASONS: SeasonRule[] = [
  { id: "winter", name: "Winter", from: [12, 21], theme: "night-shift", accent: "cyan" },
  { id: "spring", name: "Spring", from: [3, 20], theme: "pop-block", accent: "green" },
  { id: "summer", name: "Summer", from: [6, 21], theme: "pop-block", accent: "tomato" },
  { id: "autumn", name: "Autumn", from: [9, 22], theme: "night-shift", accent: "amber" },
];

export function seasonFor(date: Date): SeasonRule {
  const md = (date.getMonth() + 1) * 100 + date.getDate();
  const sorted = [...SEASONS].sort((a, b) => a.from[0] * 100 + a.from[1] - (b.from[0] * 100 + b.from[1]));
  // The latest rule whose start is on or before today; wrap to the last rule of the year.
  let pick = sorted[sorted.length - 1];
  for (const s of sorted) if (s.from[0] * 100 + s.from[1] <= md) pick = s;
  return pick;
}

export interface ThemeChoice {
  mode: "season" | "fixed";
  theme: string;
  accent: string;
}

export function resolveTheme(choice: ThemeChoice, now = new Date()): { theme: Theme; accent: Accent; season?: SeasonRule } {
  let themeId = choice.theme;
  let accentId = choice.accent;
  let season: SeasonRule | undefined;
  if (choice.mode === "season") {
    season = seasonFor(now);
    themeId = season.theme;
    accentId = season.accent;
  }
  const theme = THEMES.find((t) => t.id === themeId) ?? THEMES[0];
  const accent = theme.accents.find((a) => a.id === accentId) ?? theme.accents[0];
  return { theme, accent, season };
}

export function applyTheme(el: HTMLElement, theme: Theme, accent: Accent): void {
  el.dataset.theme = theme.id;
  el.dataset.pieces = theme.pieces;
  el.style.colorScheme = theme.scheme;
  el.style.setProperty("--accent", accent.value);
  el.style.setProperty("--accent-ink", accent.ink);
  for (const [k, v] of Object.entries(theme.tokens)) el.style.setProperty(k, v);
  const meta = document.querySelector('meta[name="theme-color"]');
  if (meta) meta.setAttribute("content", theme.tokens["--bg"]);
}
