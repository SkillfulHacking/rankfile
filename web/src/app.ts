import { APP_NAME } from "./config";
import { h, icon, clear, toast } from "./dom";
import { applyTheme, resolveTheme } from "./themes";
import { loadSettings, saveSettings, type Settings } from "./store";
import { RelayClient, type ServerMsg, type InviteInfo } from "./relay";
import { injectPieceSprites } from "./board";
import { pieceHref } from "./board";
import { svgUse } from "./dom";

export interface Route {
  name: string;
  parts: string[];
  query: URLSearchParams;
}

export function parseRoute(hash = location.hash): Route {
  const raw = hash.replace(/^#\/?/, "");
  const [path, qs = ""] = raw.split("?");
  const parts = path.split("/").filter(Boolean).map(decodeURIComponent);
  return { name: parts[0] ?? "", parts, query: new URLSearchParams(qs) };
}

export type View = (app: App, route: Route) => HTMLElement | Promise<HTMLElement>;

/** The app shell: owns settings, the relay connection, the header and the current view. */
export class App {
  settings: Settings;
  relay: RelayClient | null = null;
  readonly root: HTMLElement;
  private main: HTMLElement;
  private header: HTMLElement;
  private views: Record<string, View> = {};
  private teardown: (() => void)[] = [];
  private inviteHost: HTMLElement;
  /** Set by the online game view so incoming moves reach it. */
  gameSink: ((m: ServerMsg) => void) | null = null;

  constructor(root: HTMLElement) {
    this.root = root;
    this.settings = loadSettings();
    injectPieceSprites();
    this.header = h("header", { class: "topbar" });
    this.main = h("main", { class: "view", id: "main", tabindex: "-1" });
    this.inviteHost = h("div", { class: "invite-host", "aria-live": "polite" });
    root.replaceChildren(this.header, this.main, this.inviteHost, h("div", { id: "toasts", class: "toasts" }));
    this.applyTheme();
    window.addEventListener("hashchange", () => this.route());
    document.addEventListener("visibilitychange", () => this.relay?.send({ t: "status", status: document.visibilityState === "visible" ? "online" : "away" }));
    setInterval(() => this.applyTheme(), 60 * 60 * 1000); // seasonal mode picks up date changes
  }

  register(name: string, view: View): void {
    this.views[name] = view;
  }

  applyTheme(): void {
    const { theme, accent } = resolveTheme(this.settings.theme);
    applyTheme(document.documentElement, theme, accent);
  }

  get pieceSet() {
    return resolveTheme(this.settings.theme).theme.pieces;
  }

  updateSettings(patch: Partial<Settings>): void {
    this.settings = { ...this.settings, ...patch };
    saveSettings(this.settings);
    this.applyTheme();
    this.renderHeader();
  }

  /** Switch relay (or disconnect with ""). Each relay keeps its own session token. */
  async useRelay(url: string): Promise<void> {
    this.relay?.disconnect();
    this.relay = null;
    this.updateSettings({ relayUrl: url });
    if (!url) {
      this.renderHeader();
      return;
    }
    const relay = new RelayClient(url);
    this.relay = relay;
    relay.on((m) => this.onRelay(m));
    try {
      await relay.probe();
    } catch {
      /* offline: the header shows it, play continues locally */
    }
    if (relay.token) {
      await relay.loadMe();
      if (relay.me) relay.connect();
    }
    this.renderHeader();
  }

  private onRelay(m: ServerMsg | { t: "_state" }): void {
    if (m.t === "_state") return this.renderHeader();
    if (m.t === "invite") return this.showInvite(m.invite);
    if (m.t === "invite_cancelled") document.getElementById(`invite-${m.id}`)?.remove();
    if (m.t === "game_start") {
      document.getElementById(`invite-${m.game.id}`)?.remove();
      location.hash = `#/game/${m.game.id}`;
    }
    if (m.t === "error") toast(m.msg);
    this.gameSink?.(m);
  }

  private showInvite(inv: InviteInfo): void {
    const left = Math.max(0, inv.expiresAt - Date.now());
    const color = inv.color === "r" ? "Random colors" : inv.color === "w" ? "You play Black" : "You play White";
    const tc = inv.tc ? `${inv.tc.initial / 60}+${inv.tc.increment}` : "No clock";
    const card = h(
      "section",
      { class: "invite-card", id: `invite-${inv.id}`, role: "alertdialog", "aria-label": `Challenge from ${inv.from.name}` },
      h("p", { class: "eyebrow" }, "INCOMING CHALLENGE"),
      h("p", { class: "invite-name" }, inv.from.name),
      h("p", { class: "mono small" }, `${tc} · ${color}`),
      h("div", { class: "expiry" }, h("span", { style: `animation-duration:${left}ms` })),
      h(
        "div",
        { class: "row" },
        h("button", { class: "btn primary", type: "button", onclick: () => this.relay?.send({ t: "invite_accept", id: inv.id }) }, "ACCEPT & PLAY"),
        h("button", { class: "btn", type: "button", onclick: () => { this.relay?.send({ t: "invite_decline", id: inv.id }); card.remove(); } }, "DECLINE"),
      ),
    );
    this.inviteHost.appendChild(card);
    setTimeout(() => card.remove(), left);
    if (this.settings.sounds) chime();
  }

  onTeardown(fn: () => void): void {
    this.teardown.push(fn);
  }

  async route(): Promise<void> {
    for (const fn of this.teardown.splice(0)) fn();
    this.gameSink = null;
    const route = parseRoute();
    const view = this.views[route.name] ?? this.views[""];
    this.renderHeader(route.name);
    const el = await view(this, route);
    this.main.replaceChildren(el);
    this.main.dataset.view = route.name || "home";
  }

  renderHeader(active = parseRoute().name): void {
    const r = this.relay;
    const host = r ? new URL(r.url).host : "";
    let status = "LOCAL ONLY";
    let live = "off";
    if (r) {
      if (r.state === "online") (status = `RELAY ${host} · ONLINE`), (live = "on");
      else if (r.state === "connecting") status = `RELAY ${host} · CONNECTING`;
      else if (r.state === "offline") status = `RELAY ${host} · OFFLINE`;
      else status = `RELAY ${host} · SIGNED OUT`;
    }
    const navItem = (route: string, label: string) =>
      h("a", { href: `#/${route}`, class: `nav-link${active === route ? " active" : ""}`, "aria-current": active === route ? "page" : null }, label);
    const initials = (r?.me?.name ?? "").slice(0, 2).toUpperCase();
    clear(this.header);
    this.header.append(
      h("a", { class: "brand", href: "#/" }, svgUse(pieceHref(this.pieceSet, "N"), "piece b brand-piece"), h("span", {}, APP_NAME)),
      h("nav", { class: "nav", "aria-label": "Main" }, navItem("play", "PLAY"), navItem("lobby", "LOBBY"), navItem("settings", "SETTINGS")),
      h("div", { class: "spacer" }),
      h("a", { class: `relay-pill ${live}`, href: "#/settings", title: "Relay settings" }, h("span", { class: "dot", "aria-hidden": "true" }), h("span", {}, status)),
      h("a", { class: "avatar", href: r?.me ? "#/settings" : "#/signin", "aria-label": r?.me ? `Signed in as ${r.me.name}` : "Sign in" }, initials || icon("key", 18)),
    );
  }
}

let audio: AudioContext | null = null;
function tone(freq: number, dur: number, gain = 0.06): void {
  try {
    audio ??= new AudioContext();
    const o = audio.createOscillator();
    const g = audio.createGain();
    o.type = "triangle";
    o.frequency.value = freq;
    g.gain.setValueAtTime(gain, audio.currentTime);
    g.gain.exponentialRampToValueAtTime(0.0001, audio.currentTime + dur);
    o.connect(g).connect(audio.destination);
    o.start();
    o.stop(audio.currentTime + dur);
  } catch {
    /* audio unavailable */
  }
}
export const sound = {
  move: () => tone(520, 0.08),
  capture: () => (tone(320, 0.1), setTimeout(() => tone(240, 0.12), 60)),
  end: () => (tone(660, 0.15), setTimeout(() => tone(440, 0.25), 140)),
};
function chime(): void {
  tone(880, 0.12);
  setTimeout(() => tone(1175, 0.18), 120);
}
