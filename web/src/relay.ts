import { loadSession, saveSession } from "./store";
import type { GameSnapshot, TimeControl, Color } from "./game";

/** Wire types shared with relay/ (keep in sync with relay/internal/hub/protocol.go). */
export type Presence = "online" | "away" | "offline";
export interface PublicUser {
  id: string;
  name: string;
  status: Presence;
  lastSeen: number;
  hasEmail?: boolean;
}
export interface Me {
  id: string;
  name: string;
  email?: string;
  passkeys: number;
}
export interface Health {
  name: string;
  version: string;
  email: boolean;
  passkeys: boolean;
  rpId: string;
  openSignup: boolean;
}
export interface InviteInfo {
  id: string;
  from: { id: string; name: string };
  tc: TimeControl | null;
  /** Colour the *inviter* plays: w, b or r (random). */
  color: Color | "r";
  expiresAt: number;
}
export interface OnlineGame extends GameSnapshot {
  /** Server wall clock when the side to move started thinking. */
  turnStartedAt: number | null;
  serverNow: number;
}

export type ServerMsg =
  | { t: "presence"; users: PublicUser[] }
  | { t: "presence_update"; user: PublicUser }
  | { t: "invite"; invite: InviteInfo }
  | { t: "invite_sent"; id: string; to: string }
  | { t: "invite_failed"; id: string; to: string; reason: "offline" | "busy" | "expired" }
  | { t: "invite_declined"; id: string; by: string }
  | { t: "invite_cancelled"; id: string }
  | { t: "game_start"; game: OnlineGame }
  | { t: "game_state"; game: OnlineGame }
  | { t: "move"; game: string; uci: string; ply: number; clock: { w: number; b: number }; serverNow: number }
  | { t: "draw_offer"; game: string; from: Color }
  | { t: "draw_declined"; game: string }
  | { t: "game_end"; game: string; result: GameSnapshot["result"]; clock: { w: number; b: number } }
  | { t: "error"; msg: string; ref?: string };

export type ClientMsg =
  | { t: "status"; status: "online" | "away" }
  | { t: "challenge"; to: string; tc: TimeControl | null; color: Color | "r" }
  | { t: "invite_accept"; id: string }
  | { t: "invite_decline"; id: string }
  | { t: "invite_cancel"; id: string }
  | { t: "move"; game: string; uci: string; ply: number }
  | { t: "resign"; game: string }
  | { t: "draw_offer"; game: string }
  | { t: "draw_reply"; game: string; accept: boolean }
  | { t: "flag"; game: string }
  | { t: "end"; game: string; reason: string }
  | { t: "sync"; game: string }
  | { t: "ping" };

export type ConnState = "none" | "connecting" | "online" | "offline" | "unauthorized";

export function normalizeRelayUrl(input: string): string {
  let s = input.trim();
  if (!s) return "";
  if (!/^https?:\/\//i.test(s)) s = (location.protocol === "https:" ? "https://" : "http://") + s;
  const u = new URL(s);
  u.hash = "";
  u.search = "";
  return u.toString().replace(/\/$/, "");
}

export class RelayClient {
  token: string | null;
  state: ConnState = "none";
  health: Health | null = null;
  me: Me | null = null;
  users: PublicUser[] = [];
  private ws: WebSocket | null = null;
  private retry = 0;
  private retryTimer: number | undefined;
  private pingTimer: number | undefined;
  private closedByUs = false;
  private listeners = new Set<(m: ServerMsg | { t: "_state" }) => void>();

  constructor(readonly url: string) {
    this.token = url ? loadSession(url) : null;
  }

  on(fn: (m: ServerMsg | { t: "_state" }) => void): () => void {
    this.listeners.add(fn);
    return () => this.listeners.delete(fn);
  }
  private emit(m: ServerMsg | { t: "_state" }): void {
    for (const fn of this.listeners) fn(m);
  }
  private setState(s: ConnState): void {
    this.state = s;
    this.emit({ t: "_state" });
  }

  async api<T>(path: string, init: RequestInit = {}): Promise<T> {
    const headers = new Headers(init.headers);
    if (init.body && !headers.has("content-type")) headers.set("content-type", "application/json");
    if (this.token) headers.set("authorization", `Bearer ${this.token}`);
    // Lets relays behind a free ngrok tunnel answer instead of showing ngrok's browser-warning page.
    headers.set("ngrok-skip-browser-warning", "1");
    const res = await fetch(this.url + path, { ...init, headers, credentials: "omit" });
    const text = await res.text();
    const data = text ? JSON.parse(text) : {};
    if (!res.ok) {
      if (res.status === 401 && this.token) this.signOutLocal();
      throw new Error(data.error || `HTTP ${res.status}`);
    }
    return data as T;
  }

  /** Fetch /api/health with a short timeout. Used by the settings "Test" button and on boot. */
  async probe(timeoutMs = 4000): Promise<Health> {
    const ctrl = new AbortController();
    const t = setTimeout(() => ctrl.abort(), timeoutMs);
    try {
      const res = await fetch(this.url + "/api/health", { signal: ctrl.signal, credentials: "omit", headers: { "ngrok-skip-browser-warning": "1" } });
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      this.health = (await res.json()) as Health;
      return this.health;
    } finally {
      clearTimeout(t);
    }
  }

  setToken(token: string | null): void {
    this.token = token;
    saveSession(this.url, token);
  }

  signOutLocal(): void {
    this.setToken(null);
    this.me = null;
    this.disconnect();
    this.setState("unauthorized");
  }

  async loadMe(): Promise<Me | null> {
    if (!this.token) return null;
    try {
      this.me = await this.api<Me>("/api/me");
    } catch {
      this.me = null;
    }
    return this.me;
  }

  connect(): void {
    if (!this.url || !this.token) {
      this.setState(this.url ? "unauthorized" : "none");
      return;
    }
    this.closedByUs = false;
    clearTimeout(this.retryTimer);
    const wsUrl = this.url.replace(/^http/, "ws") + "/api/ws";
    this.setState("connecting");
    // The token travels as a subprotocol so it never lands in URLs or proxy logs.
    const ws = new WebSocket(wsUrl, ["rankfile.v1", `bearer.${this.token}`]);
    this.ws = ws;
    ws.onopen = () => {
      this.retry = 0;
      this.setState("online");
      this.send({ t: "status", status: document.visibilityState === "visible" ? "online" : "away" });
      clearInterval(this.pingTimer);
      this.pingTimer = window.setInterval(() => this.send({ t: "ping" }), 20_000);
    };
    ws.onmessage = (ev) => {
      let msg: ServerMsg;
      try {
        msg = JSON.parse(String(ev.data));
      } catch {
        return;
      }
      if (msg.t === "presence") this.users = msg.users;
      if (msg.t === "presence_update") {
        const i = this.users.findIndex((u) => u.id === msg.user.id);
        if (i >= 0) this.users[i] = msg.user;
        else this.users.push(msg.user);
      }
      this.emit(msg);
    };
    ws.onclose = (ev) => {
      clearInterval(this.pingTimer);
      if (this.ws !== ws) return;
      this.ws = null;
      if (ev.code === 4401) {
        this.signOutLocal();
        return;
      }
      if (this.closedByUs) return;
      this.setState("offline");
      const delay = Math.min(30_000, 1000 * 2 ** this.retry++) * (0.7 + Math.random() * 0.6);
      this.retryTimer = window.setTimeout(() => this.connect(), delay);
    };
  }

  disconnect(): void {
    this.closedByUs = true;
    clearTimeout(this.retryTimer);
    clearInterval(this.pingTimer);
    this.ws?.close(1000);
    this.ws = null;
  }

  send(m: ClientMsg): boolean {
    if (this.ws?.readyState !== WebSocket.OPEN) return false;
    this.ws.send(JSON.stringify(m));
    return true;
  }

  // ---- auth ----
  magicStart(email: string, returnTo: string, invite?: string): Promise<{ ok: true; delivery: "email" | "log" }> {
    return this.api("/api/auth/magic/start", { method: "POST", body: JSON.stringify({ email, returnTo, invite }) });
  }
  async magicVerify(token: string): Promise<Me> {
    const r = await this.api<{ token: string; me: Me }>("/api/auth/magic/verify", { method: "POST", body: JSON.stringify({ token }) });
    this.setToken(r.token);
    this.me = r.me;
    return r.me;
  }
  async guest(name: string): Promise<Me> {
    const r = await this.api<{ token: string; me: Me }>("/api/auth/guest", { method: "POST", body: JSON.stringify({ name }) });
    this.setToken(r.token);
    this.me = r.me;
    return r.me;
  }
  async logout(): Promise<void> {
    try {
      await this.api("/api/auth/logout", { method: "POST" });
    } catch {
      /* already gone */
    }
    this.signOutLocal();
  }
  async setName(name: string): Promise<Me> {
    this.me = await this.api<Me>("/api/me", { method: "PATCH", body: JSON.stringify({ name }) });
    return this.me;
  }

  async passkeyRegister(): Promise<void> {
    const opts = await this.api<{ publicKey: Record<string, unknown> }>("/api/auth/passkey/register/begin", { method: "POST" });
    const cred = (await navigator.credentials.create({ publicKey: creationOptions(opts.publicKey) })) as PublicKeyCredential | null;
    if (!cred) throw new Error("Passkey creation was cancelled");
    await this.api("/api/auth/passkey/register/finish", { method: "POST", body: JSON.stringify(credentialJSON(cred)) });
    await this.loadMe();
  }

  async passkeyLogin(): Promise<Me> {
    const begin = await this.api<{ publicKey: Record<string, unknown>; session: string }>("/api/auth/passkey/login/begin", { method: "POST" });
    const cred = (await navigator.credentials.get({ publicKey: requestOptions(begin.publicKey) })) as PublicKeyCredential | null;
    if (!cred) throw new Error("Passkey sign-in was cancelled");
    const r = await this.api<{ token: string; me: Me }>(`/api/auth/passkey/login/finish?session=${encodeURIComponent(begin.session)}`, {
      method: "POST",
      body: JSON.stringify(credentialJSON(cred)),
    });
    this.setToken(r.token);
    this.me = r.me;
    return r.me;
  }

  // ---- invite links ----
  createInviteLink(body: { to?: string; email?: string; tc: TimeControl | null; color: Color | "r"; returnTo: string }): Promise<{ token: string; url: string; emailed: boolean; expiresAt: number }> {
    return this.api("/api/invites", { method: "POST", body: JSON.stringify(body) });
  }
  getInvite(token: string): Promise<{ from: { id: string; name: string }; tc: TimeControl | null; color: Color | "r"; expiresAt: number }> {
    return this.api(`/api/invites/${encodeURIComponent(token)}`);
  }
  acceptInvite(token: string): Promise<{ game: OnlineGame }> {
    return this.api(`/api/invites/${encodeURIComponent(token)}/accept`, { method: "POST" });
  }
  revokeInvite(token: string): Promise<void> {
    return this.api(`/api/invites/${encodeURIComponent(token)}`, { method: "DELETE" });
  }
  activeGames(): Promise<{ games: OnlineGame[] }> {
    return this.api("/api/games");
  }
}

// ---- WebAuthn JSON <-> binary helpers (fallback for browsers without parse*FromJSON) ----
function b64urlToBuf(s: string): ArrayBuffer {
  const pad = "=".repeat((4 - (s.length % 4)) % 4);
  const bin = atob((s + pad).replace(/-/g, "+").replace(/_/g, "/"));
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
  return out.buffer;
}
function bufToB64url(b: ArrayBuffer): string {
  const bytes = new Uint8Array(b);
  let bin = "";
  for (const x of bytes) bin += String.fromCharCode(x);
  return btoa(bin).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}
type AnyRec = Record<string, any>; // eslint-disable-line @typescript-eslint/no-explicit-any
function creationOptions(o: AnyRec): PublicKeyCredentialCreationOptions {
  const P = PublicKeyCredential as unknown as { parseCreationOptionsFromJSON?: (x: AnyRec) => PublicKeyCredentialCreationOptions };
  if (P.parseCreationOptionsFromJSON) return P.parseCreationOptionsFromJSON(o);
  return {
    ...o,
    challenge: b64urlToBuf(o.challenge),
    user: { ...o.user, id: b64urlToBuf(o.user.id) },
    excludeCredentials: (o.excludeCredentials ?? []).map((c: AnyRec) => ({ ...c, id: b64urlToBuf(c.id) })),
  } as PublicKeyCredentialCreationOptions;
}
function requestOptions(o: AnyRec): PublicKeyCredentialRequestOptions {
  const P = PublicKeyCredential as unknown as { parseRequestOptionsFromJSON?: (x: AnyRec) => PublicKeyCredentialRequestOptions };
  if (P.parseRequestOptionsFromJSON) return P.parseRequestOptionsFromJSON(o);
  return {
    ...o,
    challenge: b64urlToBuf(o.challenge),
    allowCredentials: (o.allowCredentials ?? []).map((c: AnyRec) => ({ ...c, id: b64urlToBuf(c.id) })),
  } as PublicKeyCredentialRequestOptions;
}
function credentialJSON(c: PublicKeyCredential): AnyRec {
  const withJSON = c as unknown as { toJSON?: () => AnyRec };
  if (typeof withJSON.toJSON === "function") return withJSON.toJSON();
  const r = c.response as AuthenticatorAttestationResponse & AuthenticatorAssertionResponse;
  const response: AnyRec = { clientDataJSON: bufToB64url(r.clientDataJSON) };
  if ("attestationObject" in r && r.attestationObject) response.attestationObject = bufToB64url(r.attestationObject);
  if ("authenticatorData" in r && r.authenticatorData) {
    response.authenticatorData = bufToB64url(r.authenticatorData);
    response.signature = bufToB64url(r.signature);
    if (r.userHandle) response.userHandle = bufToB64url(r.userHandle);
  }
  return { id: c.id, rawId: bufToB64url(c.rawId), type: c.type, response, clientExtensionResults: c.getClientExtensionResults() };
}
