import qrcode from "qrcode-generator";
import { App } from "../app";
import { h, icon, toast } from "../dom";
import type { Color, TimeControl } from "../game";
import type { PublicUser, ServerMsg, OnlineGame } from "../relay";
import { timeControlPicker } from "./game";
import { appReturnUrl } from "./signin";

function ago(ts: number): string {
  if (!ts) return "never signed in";
  const m = Math.round((Date.now() - ts) / 60000);
  if (m < 60) return `${m} min ago`;
  const hrs = Math.round(m / 60);
  if (hrs < 48) return `${hrs} h ago`;
  return `${Math.round(hrs / 24)} d ago`;
}

function colorPicker(onPick: (c: Color | "r") => void): HTMLElement {
  let cur: Color | "r" = "r";
  const opts: [Color | "r", string][] = [["w", "WHITE"], ["r", "RANDOM"], ["b", "BLACK"]];
  const wrap = h("div", { class: "chips", role: "radiogroup", "aria-label": "Your color" });
  const draw = () => wrap.replaceChildren(...opts.map(([v, l]) => h("button", { class: `chip ${v === cur ? "on" : ""}`, type: "button", role: "radio", "aria-checked": String(v === cur), onclick: () => ((cur = v), onPick(v), draw()) }, l)));
  draw();
  onPick(cur);
  return wrap;
}

/** Options dialog shared by "Challenge" and "Send link". Resolves null when cancelled. */
function gameOptions(title: string, sub: string, cta: string): Promise<{ tc: TimeControl | null; color: Color | "r" } | null> {
  return new Promise((resolve) => {
    let tc: TimeControl | null = null;
    let color: Color | "r" = "r";
    let result: { tc: TimeControl | null; color: Color | "r" } | null = null;
    const dlg = h(
      "dialog",
      { class: "modal", "aria-label": title },
      h("p", { class: "eyebrow" }, sub),
      h("h2", { class: "display" }, title),
      h("p", { class: "label" }, "Time control"),
      timeControlPicker({ initial: 600, increment: 5 }, (t) => (tc = t)),
      h("p", { class: "label" }, "You play"),
      colorPicker((c) => (color = c)),
      h("div", { class: "row end" }, h("button", { class: "btn", type: "button", onclick: () => dlg.close() }, "CANCEL"), h("button", { class: "btn primary", type: "button", onclick: () => ((result = { tc, color }), dlg.close()) }, cta)),
    );
    dlg.addEventListener("close", () => (dlg.remove(), resolve(result)));
    document.body.appendChild(dlg);
    dlg.showModal();
  });
}

export async function sendLinkDialog(app: App, target?: PublicUser): Promise<void> {
  const relay = app.relay!;
  const opts = await gameOptions(target ? `Invite ${target.name}` : "Invite someone", target ? `${target.status.toUpperCase()} · SEND A LINK` : "NEW PLAYER · SEND A LINK", "CREATE LINK");
  if (!opts) return;
  let link: { token: string; url: string; emailed: boolean; expiresAt: number };
  try {
    link = await relay.createInviteLink({ to: target?.id, tc: opts.tc, color: opts.color, returnTo: appReturnUrl() });
  } catch (e) {
    toast((e as Error).message);
    return;
  }
  const qr = qrcode(0, "M");
  qr.addData(link.url);
  qr.make();
  const qrEl = h("div", { class: "qr", role: "img", "aria-label": "QR code of the invite link" });
  qrEl.innerHTML = qr.createSvgTag({ cellSize: 4, margin: 2, scalable: true });
  const status = h("p", { class: "small muted", role: "status" });
  const emailInput = h("input", { id: "invite-email", type: "email", placeholder: "friend@example.net", autocomplete: "off" }) as HTMLInputElement;
  const sendEmail = async (email?: string) => {
    status.textContent = "Sending…";
    try {
      await relay.api(`/api/invites/${encodeURIComponent(link.token)}/email`, { method: "POST", body: JSON.stringify({ email, returnTo: appReturnUrl() }) });
      status.textContent = "Sent. The link signs them in and drops them into this game.";
    } catch (e) {
      status.textContent = (e as Error).message;
    }
  };
  const emailBlock = !relay.health?.email
    ? h("p", { class: "small muted" }, "This relay can’t send email — share the link or QR instead.")
    : target?.hasEmail
      ? h("button", { class: "btn primary wide", type: "button", onclick: () => sendEmail() }, icon("mail"), ` EMAIL ${target.name.toUpperCase()}`)
      : h("form", { class: "stack", onsubmit: (e: Event) => (e.preventDefault(), sendEmail(emailInput.value.trim())) }, h("label", { class: "label", for: "invite-email" }, "Email"), h("div", { class: "row" }, emailInput, h("button", { class: "btn primary", type: "submit" }, "SEND")));
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(link.url);
      status.textContent = "Link copied.";
    } catch {
      status.textContent = "Copy failed — select the link and copy it.";
    }
  };
  const share = (navigator as Navigator & { share?: (d: ShareData) => Promise<void> }).share
    ? h("button", { class: "btn", type: "button", onclick: () => navigator.share({ title: "Chess?", text: `${relay.me?.name} invited you to a game`, url: link.url }).catch(() => {}) }, "SHARE…")
    : null;
  const hours = Math.round((link.expiresAt - Date.now()) / 3_600_000);
  const dlg = h(
    "dialog",
    { class: "modal wide", "aria-label": "Invite link" },
    h("div", { class: "row between" }, h("p", { class: "eyebrow" }, "INVITE LINK"), h("button", { class: "ctl icon-only", type: "button", "aria-label": "Close", onclick: () => dlg.close() }, icon("x"))),
    h("h2", { class: "display" }, target ? `${target.name} isn’t around. Send a link.` : "Send a link."),
    h("p", { class: "muted" }, "Opening it signs them in and drops them straight into this game."),
    emailBlock,
    h("div", { class: "divider" }, h("span", {}, "OR SHARE IT — WORKS ON MESH, NO EMAIL")),
    h(
      "div",
      { class: "share-row" },
      qrEl,
      h("div", { class: "stack grow" }, h("input", { class: "mono", readonly: true, value: link.url, "aria-label": "Invite link", onfocus: (e: Event) => (e.target as HTMLInputElement).select() }), h("div", { class: "row" }, h("button", { class: "btn", type: "button", onclick: copy }, icon("copy"), " COPY"), share)),
    ),
    h("div", { class: "row between small muted" }, h("span", {}, `Single use · expires in ${hours} h`), h("button", { class: "linklike", type: "button", onclick: async () => { await relay.revokeInvite(link.token).catch(() => {}); dlg.close(); toast("Invite revoked"); } }, "REVOKE")),
    status,
  );
  dlg.addEventListener("close", () => dlg.remove());
  document.body.appendChild(dlg);
  dlg.showModal();
}

export const lobbyView = async (app: App): Promise<HTMLElement> => {
  const relay = app.relay;
  if (!relay) {
    location.hash = "#/signin";
    return h("div");
  }
  if (!relay.me) await relay.loadMe();
  if (!relay.me) {
    location.hash = "#/signin";
    return h("div");
  }
  if (relay.state !== "online" && relay.state !== "connecting") relay.connect();

  const listOnline = h("ul", { class: "people" });
  const listAway = h("ul", { class: "people" });
  const countOnline = h("span", {});
  const countAway = h("span", {});
  const gamesBox = h("div", { class: "stack" });
  const pending = new Map<string, string>(); // inviteId -> userId

  const challenge = async (u: PublicUser) => {
    const o = await gameOptions(`Challenge ${u.name}`, "LIVE INVITE", "SEND CHALLENGE");
    if (!o) return;
    if (!relay.send({ t: "challenge", to: u.id, tc: o.tc, color: o.color })) toast("Not connected to the relay");
  };

  const row = (u: PublicUser) => {
    const online = u.status === "online";
    const action = online
      ? h("button", { class: "btn primary", type: "button", onclick: () => challenge(u) }, "CHALLENGE")
      : h("button", { class: "btn", type: "button", onclick: () => sendLinkDialog(app, u) }, icon("link", 16), " SEND LINK");
    const sub = u.status === "online" ? "IN LOBBY" : u.status === "away" ? "AWAY" : `OFFLINE · ${ago(u.lastSeen).toUpperCase()}`;
    return h("li", { class: `person ${u.status}` }, h("span", { class: `presence ${u.status}`, "aria-label": u.status }), h("div", { class: "grow" }, h("span", { class: "person-name" }, u.name), h("span", { class: "eyebrow" }, sub)), action);
  };

  const draw = () => {
    const others = relay.users.filter((u) => u.id !== relay.me?.id);
    const on = others.filter((u) => u.status === "online");
    const off = others.filter((u) => u.status !== "online").sort((a, b) => (a.status === "away" ? -1 : 0) - (b.status === "away" ? -1 : 0) || b.lastSeen - a.lastSeen);
    countOnline.textContent = `ONLINE — ${on.length}`;
    countAway.textContent = `AWAY / OFFLINE — ${off.length}`;
    listOnline.replaceChildren(...(on.length ? on.map(row) : [h("li", { class: "person empty muted" }, "Nobody else is online right now.")]));
    listAway.replaceChildren(...(off.length ? off.map(row) : [h("li", { class: "person empty muted" }, "No one else has joined this relay yet. Send someone a link.")]));
  };

  const loadGames = async () => {
    try {
      const { games } = await relay.activeGames();
      gamesBox.replaceChildren(
        ...games
          .filter((g: OnlineGame) => !g.result)
          .map((g: OnlineGame) => {
            const opp = g.white.id === relay.me!.id ? g.black.name : g.white.name;
            return h("a", { class: "game-link", href: `#/game/${g.id}` }, h("span", {}, `VS ${opp.toUpperCase()}`), h("span", { class: "mono small" }, `${g.moves.length} PLIES · RESUME →`));
          }),
      );
    } catch {
      /* offline */
    }
  };

  const off = relay.on((m: ServerMsg | { t: "_state" }) => {
    if (m.t === "presence" || m.t === "presence_update" || m.t === "_state") draw();
    if (m.t === "invite_sent") {
      pending.set(m.id, m.to);
      toast("Challenge sent — waiting for them to accept");
    }
    if (m.t === "invite_declined") toast("Challenge declined");
    if (m.t === "invite_failed") {
      const u = relay.users.find((x) => x.id === m.to);
      toast(m.reason === "offline" ? "They just went offline — send a link instead" : "Challenge expired");
      if (u && m.reason === "offline") sendLinkDialog(app, u);
    }
  });
  app.onTeardown(off);
  draw();
  loadGames();

  return h(
    "div",
    { class: "lobby" },
    h(
      "section",
      { class: "lobby-main" },
      h("h1", { class: "display-xl" }, "Who’s", h("br"), "around"),
      h("p", { class: "muted" }, `Signed in as ${relay.me.name}. Challenge anyone online; send a link to anyone who isn’t.`),
      h("div", { class: "band" }, countOnline),
      listOnline,
      h("div", { class: "band outline" }, countAway),
      listAway,
    ),
    h(
      "aside",
      { class: "lobby-side" },
      h("div", { class: "card" }, h("p", { class: "eyebrow" }, "NEW GAME"), h("button", { class: "btn primary wide", type: "button", onclick: () => sendLinkDialog(app) }, icon("link", 16), " INVITE SOMEONE NEW"), h("a", { class: "btn wide", href: "#/play" }, "HOT-SEAT ON THIS SCREEN")),
      h("div", { class: "card" }, h("p", { class: "eyebrow" }, "YOUR GAMES"), gamesBox),
    ),
  );
};
