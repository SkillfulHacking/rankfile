import { App, Route } from "../app";
import { h } from "../dom";
import { normalizeRelayUrl } from "../relay";
import { authPanel } from "./signin";

/** #/join/<inviteToken>?relay=<url> — someone sent you a link. */
export const joinView = async (app: App, route: Route): Promise<HTMLElement> => {
  const token = route.parts[1];
  const relayParam = route.query.get("relay");
  const box = h("div", { class: "join" });

  if (relayParam) {
    let url: string;
    try {
      url = normalizeRelayUrl(relayParam);
    } catch {
      return h("div", { class: "empty-state" }, h("h2", { class: "display" }, "Broken invite link"));
    }
    if (url !== app.settings.relayUrl) {
      // Switching relays changes who you talk to: ask first, never silently.
      const host = new URL(url).host;
      return h(
        "div",
        { class: "empty-state" },
        h("p", { class: "eyebrow" }, "INVITE"),
        h("h2", { class: "display" }, "Connect to this relay?"),
        h("p", { class: "muted" }, `This invite is hosted on `, h("strong", { class: "mono" }, host), app.settings.relayUrl ? `. You’re currently using ${new URL(app.settings.relayUrl).host}; your sign-in there is kept.` : "."),
        h("div", { class: "row" }, h("button", { class: "btn primary", type: "button", onclick: async () => { await app.useRelay(url); history.replaceState(null, "", `#/join/${token}`); app.route(); } }, `USE ${host.toUpperCase()}`), h("a", { class: "btn", href: "#/" }, "CANCEL")),
      );
    }
  }
  const relay = app.relay;
  if (!relay) return h("div", { class: "empty-state" }, h("h2", { class: "display" }, "This invite needs a relay"), h("a", { class: "btn", href: "#/signin" }, "SET ONE UP"));

  let info: Awaited<ReturnType<typeof relay.getInvite>>;
  try {
    info = await relay.getInvite(token);
  } catch (e) {
    return h("div", { class: "empty-state" }, h("p", { class: "eyebrow" }, "INVITE"), h("h2", { class: "display" }, "This invite is used or expired"), h("p", { class: "muted" }, (e as Error).message), h("a", { class: "btn", href: "#/" }, "HOME"));
  }
  const tc = info.tc ? `${info.tc.initial / 60}+${info.tc.increment}` : "No clock";
  const color = info.color === "r" ? "Random colors" : info.color === "w" ? "You play Black" : "You play White";
  const accept = async () => {
    try {
      const { game } = await relay.acceptInvite(token);
      relay.connect();
      location.hash = `#/game/${game.id}`;
    } catch (e) {
      box.append(h("p", { class: "muted" }, (e as Error).message));
    }
  };
  const head = [h("p", { class: "eyebrow" }, "YOU’RE INVITED"), h("h1", { class: "display-xl" }, `${info.from.name}`, h("br"), "wants a game"), h("p", { class: "mono" }, `${tc} · ${color}`)];
  if (!relay.me) await relay.loadMe();
  if (relay.me) box.append(...head, h("button", { class: "btn primary", type: "button", onclick: accept }, "ACCEPT & PLAY"));
  else box.append(...head, h("div", { class: "auth-card" }, authPanel(app, { invite: token, after: accept })));
  return box;
};
