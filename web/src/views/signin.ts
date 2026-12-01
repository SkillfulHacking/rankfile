import { App, Route } from "../app";
import { APP_NAME } from "../config";
import { h, icon, toast } from "../dom";
import { normalizeRelayUrl } from "../relay";
import { pieceHref } from "../board";
import { svgUse } from "../dom";

/** URL the relay should send people back to (this app, wherever it is hosted). */
export function appReturnUrl(): string {
  return location.origin + location.pathname;
}

function hero(app: App): HTMLElement {
  const set = app.pieceSet;
  const cells: HTMLElement[] = [];
  const pieces: Record<string, [string, "w" | "b"]> = { "0,4": ["K", "b"], "1,1": ["P", "b"], "1,3": ["N", "w"], "2,2": ["Q", "w"], "2,5": ["B", "b"], "3,0": ["P", "w"], "3,4": ["K", "w"] };
  for (let r = 0; r < 4; r++)
    for (let f = 0; f < 6; f++) {
      const p = pieces[`${r},${f}`];
      const cls = `sq ${(r + f) % 2 === 0 ? "light" : "dark"}${r === 1 && f === 3 ? " last" : ""}`;
      cells.push(h("div", { class: cls }, p ? svgUse(pieceHref(set, p[0] as "K"), `piece ${p[1]}`) : null));
    }
  return h(
    "section",
    { class: "hero" },
    h("div", { class: "hero-board", "aria-hidden": "true" }, cells),
    h("h1", { class: "hero-title" }, "Two players.", h("br"), "One board.", h("br"), "Any network."),
    h("p", { class: "muted hero-copy" }, `${APP_NAME} plays over the internet, across a local mesh, or pass-and-play on one screen. It keeps working when the internet doesn’t.`),
  );
}

function relaySetup(app: App): HTMLElement {
  const input = h("input", { id: "relay-url", type: "url", placeholder: "https://relay.example.net or mesh.local:8443", value: app.settings.relayUrl, autocomplete: "off", spellcheck: "false" }) as HTMLInputElement;
  const msg = h("p", { class: "small muted", role: "status" });
  const go = async () => {
    let url: string;
    try {
      url = normalizeRelayUrl(input.value);
    } catch {
      msg.textContent = "That doesn’t look like an address.";
      return;
    }
    msg.textContent = "Checking…";
    await app.useRelay(url);
    if (app.relay?.health) app.route();
    else msg.textContent = "No relay answered at that address. Check it, or play locally.";
  };
  return h(
    "div",
    { class: "stack" },
    h("p", { class: "eyebrow" }, "CONNECT"),
    h("h2", { class: "display" }, "Pick a relay"),
    h("p", { class: "muted" }, "Online play goes through a small relay server — yours on a VPS, or one running on a mesh node. Paste its address."),
    h("label", { for: "relay-url", class: "label" }, "Relay address"),
    h("div", { class: "row" }, input, h("button", { class: "btn primary", type: "button", onclick: go }, "CONNECT")),
    msg,
  );
}

export function authPanel(app: App, opts: { invite?: string; after?: () => void } = {}): HTMLElement {
  const relay = app.relay!;
  const hlth = relay.health;
  const host = new URL(relay.url).host;
  const done = () => {
    relay.connect();
    app.renderHeader();
    if (opts.after) opts.after();
    else location.hash = "#/lobby";
  };
  const status = h("p", { class: "small muted", role: "status" });
  const parts: (HTMLElement | null)[] = [
    h("p", { class: "eyebrow" }, `SIGN IN · ${host.toUpperCase()}`),
    h("h2", { class: "display" }, "Welcome back"),
    h("p", { class: "muted" }, "No passwords. Use a passkey on this device, or get a one-time link by email."),
  ];
  const passkeyOk = !!hlth?.passkeys && !!window.PublicKeyCredential && (location.hostname === hlth.rpId || location.hostname.endsWith("." + hlth.rpId));
  if (passkeyOk) {
    parts.push(
      h("button", {
        class: "btn primary wide",
        type: "button",
        onclick: async () => {
          try {
            await relay.passkeyLogin();
            done();
          } catch (e) {
            status.textContent = (e as Error).message;
          }
        },
      }, icon("key"), " CONTINUE WITH PASSKEY"),
    );
  }
  const email = h("input", { id: "email", type: "email", autocomplete: "email", placeholder: "you@example.net", required: true }) as HTMLInputElement;
  const form = h(
    "form",
    {
      class: "stack",
      onsubmit: async (e: Event) => {
        e.preventDefault();
        status.textContent = "Sending…";
        try {
          const r = await relay.magicStart(email.value.trim(), appReturnUrl(), opts.invite);
          status.textContent = r.delivery === "email" ? `Check ${email.value.trim()} for your sign-in link. It works once and expires in 15 minutes.` : "This relay has no email set up: the link was written to the relay’s log. Ask its operator, or use a passkey.";
        } catch (err) {
          status.textContent = (err as Error).message;
        }
      },
    },
    h("label", { for: "email", class: "label" }, "Email me a magic link"),
    h("div", { class: "row" }, email, h("button", { class: "btn", type: "submit" }, icon("mail"), " SEND LINK")),
  );
  parts.push(hlth?.email === false && !hlth.openSignup ? h("p", { class: "small muted" }, "Note: this relay can’t send email; links go to its log.") : null, form);
  if (hlth?.openSignup) {
    const name = h("input", { id: "guest", maxlength: "24", placeholder: "Callsign or nickname", autocomplete: "nickname" }) as HTMLInputElement;
    parts.push(
      h(
        "form",
        {
          class: "stack",
          onsubmit: async (e: Event) => {
            e.preventDefault();
            try {
              await relay.guest(name.value.trim());
              done();
            } catch (err) {
              status.textContent = (err as Error).message;
            }
          },
        },
        h("label", { for: "guest", class: "label" }, "Or join this network with just a name"),
        h("div", { class: "row" }, name, h("button", { class: "btn", type: "submit" }, "JOIN")),
      ),
    );
  }
  parts.push(status);
  return h("div", { class: "stack" }, ...parts);
}

export const signinView = (app: App, _route: Route): HTMLElement => {
  let right: HTMLElement;
  if (!app.relay) right = relaySetup(app);
  else if (app.relay.me) {
    location.hash = "#/lobby";
    right = h("div");
  } else right = authPanel(app);
  return h(
    "div",
    { class: "split" },
    hero(app),
    h(
      "section",
      { class: "auth-col" },
      h("div", { class: "auth-card" }, right, h("div", { class: "local-note" }, icon("wifi"), h("span", {}, "No connection? Hot-seat play needs no account."), h("a", { href: "#/play" }, "PLAY LOCALLY →"))),
    ),
  );
};

/** #/auth/magic/<token>?relay=… — landing page for emailed links. */
export const magicView = async (app: App, route: Route): Promise<HTMLElement> => {
  const token = route.parts[2];
  const relayParam = route.query.get("relay");
  const invite = route.query.get("invite");
  if (relayParam && relayParam !== app.settings.relayUrl) await app.useRelay(normalizeRelayUrl(relayParam));
  const box = h("div", { class: "empty-state" }, h("p", { class: "eyebrow" }, "SIGNING IN"), h("h2", { class: "display" }, "One moment…"));
  try {
    await app.relay!.magicVerify(token);
    app.relay!.connect();
    app.renderHeader();
    history.replaceState(null, "", invite ? `#/join/${invite}` : "#/lobby");
    app.route();
  } catch (e) {
    box.replaceChildren(h("p", { class: "eyebrow" }, "LINK DIDN’T WORK"), h("h2", { class: "display" }, "That link is used or expired"), h("p", { class: "muted" }, String((e as Error).message)), h("a", { class: "btn primary", href: "#/signin" }, "GET A NEW LINK"));
    toast("Sign-in link failed");
  }
  return box;
};
