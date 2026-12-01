import type { ThemeChoice } from "./themes";

/** Persistent per-browser settings. Storage can be unavailable (private mode, sandboxed frames), so every access is guarded. */
export interface Settings {
  theme: ThemeChoice;
  relayUrl: string;
  sounds: boolean;
  showCoords: boolean;
  autoFlip: boolean;
}

const KEY = "rankfile.settings.v1";
const SESSION_PREFIX = "rankfile.session.";
const LOCAL_GAME = "rankfile.localgame.v1";

export const DEFAULT_SETTINGS: Settings = {
  theme: { mode: "fixed", theme: "night-shift", accent: "lime" },
  relayUrl: "",
  sounds: true,
  showCoords: true,
  autoFlip: false,
};

function read(key: string): string | null {
  try {
    return localStorage.getItem(key);
  } catch {
    return null;
  }
}
function write(key: string, value: string | null): void {
  try {
    if (value === null) localStorage.removeItem(key);
    else localStorage.setItem(key, value);
  } catch {
    /* storage unavailable: settings live for this tab only */
  }
}

export function loadSettings(): Settings {
  const raw = read(KEY);
  if (!raw) return structuredClone(DEFAULT_SETTINGS);
  try {
    const parsed = JSON.parse(raw) as Partial<Settings>;
    return { ...structuredClone(DEFAULT_SETTINGS), ...parsed, theme: { ...DEFAULT_SETTINGS.theme, ...(parsed.theme ?? {}) } };
  } catch {
    return structuredClone(DEFAULT_SETTINGS);
  }
}

export function saveSettings(s: Settings): void {
  write(KEY, JSON.stringify(s));
}

/** Session tokens are stored per relay origin so switching relays never leaks a token to another server. */
export function relayKey(url: string): string {
  try {
    return new URL(url).origin;
  } catch {
    return url;
  }
}
export function loadSession(relayUrl: string): string | null {
  return read(SESSION_PREFIX + relayKey(relayUrl));
}
export function saveSession(relayUrl: string, token: string | null): void {
  write(SESSION_PREFIX + relayKey(relayUrl), token);
}

export function loadLocalGame<T>(): T | null {
  const raw = read(LOCAL_GAME);
  if (!raw) return null;
  try {
    return JSON.parse(raw) as T;
  } catch {
    return null;
  }
}
export function saveLocalGame(data: unknown | null): void {
  write(LOCAL_GAME, data === null ? null : JSON.stringify(data));
}
