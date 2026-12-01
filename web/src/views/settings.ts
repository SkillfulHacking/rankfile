import { App } from "../app";
import { APP_NAME, APP_VERSION } from "../config";
import { h, icon, toast } from "../dom";
import { normalizeRelayUrl, RelayClient } from "../relay";
import { THEMES, SEASONS, resolveTheme, seasonFor } from "../themes";
import { pieceHref } from "../board";
import { svgUse } from "../dom";

function section(title: string, ...body: (HTMLElement | null)[]): HTMLElement {
  return h("section", { class: "settings-section" }, h("h2", { class: "section-title" }, title), ...body);
}

function relaySection(app: App): HTMLElement {
  const input = h("input", { id: "relay", type: "url", value: app.settings.relayUrl, placeholder: "https://relay.example.net", spellcheck: "false", autocomplete: "off" }) as HTMLInputElement;
  const status = h("p", { class: "small muted", role: "status" });
  const describe = () => {
    const r = app.relay;
    if (!r) return (status.textContent = "No relay — local hot-seat only.");
    const hl = r.health;
    status.textContent = hl ? `${hl.name} ${hl.version} · email ${hl.email ? "on" : "off (links go to the relay log)"} · passkeys ${hl.passkeys ? `on (${hl.rpId})` : "off"}${hl.openSignup ? " · open sign-up" : ""} · ${r.state}` : `Can’t reach ${r.url} right now.`;
  };
  describe();
  const test = async () => {
    try {
      const url = normalizeRelayUrl(input.value);
      status.textContent = "Testing…";
      const hl = await new RelayClient(url).probe();
      status.textContent = `OK — ${hl.name} ${hl.version} answered.`;
    } catch (e) {
      status.textContent = `No answer: ${(e as Error).message}`;
    }
  };
  const save = async () => {
    let url = "";
    try {
      url = input.value.trim() ? normalizeRelayUrl(input.value) : "";
    } catch {
      return (status.textContent = "That address isn’t valid.");
    }
    await app.useRelay(url);
    input.value = url;
    describe();
    toast(url ? "Relay saved" : "Relay removed — local only");
    app.route();
  };
  return section(
    "Relay",
    h("p", { class: "muted" }, "The server that carries presence, invites and online moves. Use a hosted one, or a relay on your mesh node. Each relay keeps its own sign-in."),
    h("label", { class: "label", for: "relay" }, "Relay address"),
    h("div", { class: "row" }, input, h("button", { class: "btn", type: "button", onclick: test }, "TEST"), h("button", { class: "btn primary", type: "button", onclick: save }, "SAVE")),
    status,
  );
}

function accountSection(app: App): HTMLElement | null {
  const r = app.relay;
  if (!r) return null;
  if (!r.me) return section("Account", h("p", { class: "muted" }, "Not signed in on this relay."), h("a", { class: "btn primary", href: "#/signin" }, "SIGN IN"));
  const name = h("input", { id: "name", value: r.me.name, maxlength: "24", autocomplete: "nickname" }) as HTMLInputElement;
  const hl = r.health;
  const passkeyOk = !!hl?.passkeys && !!window.PublicKeyCredential && (location.hostname === hl.rpId || location.hostname.endsWith("." + hl.rpId));
  return section(
    "Account",
    h("p", { class: "muted" }, r.me.email ? `Signed in as ${r.me.email}.` : "Signed in with a name only (open sign-up)."),
    h("label", { class: "label", for: "name" }, "Display name — what other players see"),
    h("div", { class: "row" }, name, h("button", { class: "btn", type: "button", onclick: async () => { try { await r.setName(name.value.trim()); toast("Name saved"); app.renderHeader(); } catch (e) { toast((e as Error).message); } } }, "SAVE")),
    passkeyOk
      ? h("div", { class: "row" }, h("span", { class: "muted grow" }, `${r.me.passkeys} passkey${r.me.passkeys === 1 ? "" : "s"} on this account.`), h("button", { class: "btn", type: "button", onclick: async () => { try { await r.passkeyRegister(); toast("Passkey added"); app.route(); } catch (e) { toast((e as Error).message); } } }, icon("key"), " ADD PASSKEY"))
      : h("p", { class: "small muted" }, hl?.passkeys ? `Passkeys for this relay work on ${hl.rpId} only.` : "This relay has passkeys turned off."),
    h("button", { class: "btn danger", type: "button", onclick: async () => { await r.logout(); app.route(); } }, "SIGN OUT"),
  );
}

function themeSection(app: App): HTMLElement {
  const wrap = h("div", { class: "stack" });
  const draw = () => {
    const choice = app.settings.theme;
    const { theme: active, accent } = resolveTheme(choice);
    const season = seasonFor(new Date());
    const seasonal = choice.mode === "season";
    const toggle = h(
      "label",
      { class: "toggle-row" },
      h("input", { type: "checkbox", checked: seasonal, onchange: (e: Event) => { app.updateSettings({ theme: { ...choice, mode: (e.target as HTMLInputElement).checked ? "season" : "fixed" } }); draw(); } }),
      h("span", { class: "grow" }, h("strong", {}, "Follow the season"), h("span", { class: "small muted block" }, `Now: ${season.name} → ${THEMES.find((t) => t.id === season.theme)?.name} / ${season.accent}. Schedule: ${SEASONS.map((s) => `${s.name} ${s.from[0]}/${s.from[1]}`).join(", ")}.`)),
    );
    const cards = THEMES.map((t) =>
      h(
        "button",
        { class: `theme-card ${t.id === active.id ? "on" : ""}`, type: "button", disabled: seasonal, "aria-pressed": String(t.id === active.id), onclick: () => { app.updateSettings({ theme: { mode: "fixed", theme: t.id, accent: t.accents[0].id } }); draw(); } },
        h("span", { class: "theme-preview", style: `background:${t.tokens["--bg"]};--accent:${t.accents[0].value};${Object.entries(t.tokens).filter(([k]) => k.startsWith("--piece")).map(([k, v]) => `${k}:${v}`).join(";")}` }, ...["K", "Q", "N"].map((p, i) => h("span", { class: "tp-sq", style: `background:${i % 2 ? t.tokens["--sq-light"] : t.accents[0].value}` }, svgUse(pieceHref(t.pieces, p as "K"), `piece ${i % 2 ? "b" : "w"}`)))),
        h("span", { class: "theme-name" }, t.name),
        h("span", { class: "small muted" }, `${t.scheme} · ${t.pieces === "cyber" ? "Cyber" : "Toon"} pieces`),
      ),
    );
    const accents = h(
      "div",
      { class: "chips", role: "radiogroup", "aria-label": "Accent" },
      ...active.accents.map((a) =>
        h("button", { class: `chip swatch ${a.id === accent.id ? "on" : ""}`, type: "button", disabled: seasonal, role: "radio", "aria-checked": String(a.id === accent.id), onclick: () => { app.updateSettings({ theme: { mode: "fixed", theme: active.id, accent: a.id } }); draw(); } }, h("span", { class: "sw", style: `background:${a.value}` }), a.name.toUpperCase()),
      ),
    );
    wrap.replaceChildren(toggle, h("div", { class: "theme-grid" }, cards), h("p", { class: "label" }, "Accent"), accents);
  };
  draw();
  return section("Appearance", wrap);
}

function boardSection(app: App): HTMLElement {
  const opt = (key: "showCoords" | "sounds" | "autoFlip", label: string, hint: string) =>
    h("label", { class: "toggle-row" }, h("input", { type: "checkbox", checked: app.settings[key], onchange: (e: Event) => app.updateSettings({ [key]: (e.target as HTMLInputElement).checked }) }), h("span", { class: "grow" }, h("strong", {}, label), h("span", { class: "small muted block" }, hint)));
  return section("Board", opt("showCoords", "Coordinates", "Show a–h and 1–8 on the board edge."), opt("sounds", "Sounds", "Move, capture and invite chimes."), opt("autoFlip", "Auto-flip in hot-seat", "Turn the board to face whoever is moving."));
}

export const settingsView = (app: App): HTMLElement =>
  h(
    "div",
    { class: "settings" },
    h("h1", { class: "display-xl" }, "Settings"),
    relaySection(app),
    accountSection(app),
    themeSection(app),
    boardSection(app),
    h("p", { class: "small muted" }, `${APP_NAME} ${APP_VERSION} · works offline once loaded · pieces & code are yours to fork.`),
  );
