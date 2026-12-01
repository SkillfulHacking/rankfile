import "@fontsource-variable/archivo/wdth.css";
import "@fontsource-variable/jetbrains-mono/index.css";
import "./styles.css";
import { App } from "./app";
import { RelayClient } from "./relay";
import { playView, onlineGameView } from "./views/game";
import { lobbyView } from "./views/lobby";
import { signinView, magicView } from "./views/signin";
import { joinView } from "./views/join";
import { settingsView } from "./views/settings";

async function boot(): Promise<void> {
  const app = new App(document.getElementById("app")!);
  app.register("play", playView);
  app.register("game", onlineGameView);
  app.register("lobby", lobbyView);
  app.register("signin", signinView);
  app.register("join", joinView);
  app.register("settings", settingsView);
  app.register("auth", (a, r) => (r.parts[1] === "magic" ? magicView(a, r) : signinView(a, r)));
  app.register("", (a, r) => {
    // Home: lobby when signed in to a relay, otherwise the sign-in / local-play screen.
    if (a.relay?.me) {
      location.hash = "#/lobby";
      return lobbyView(a);
    }
    return signinView(a, r);
  });

  let relayUrl = app.settings.relayUrl;
  // Zero-config on a mesh: when this page is served by a relay, use it.
  if (!relayUrl && location.protocol.startsWith("http")) {
    try {
      const same = new RelayClient(location.origin + location.pathname.replace(/\/[^/]*$/, ""));
      await same.probe(1500);
      relayUrl = same.url;
    } catch {
      /* a static host such as GitHub Pages: no relay here */
    }
  }
  if (relayUrl) await app.useRelay(relayUrl);
  await app.route();

  if ("serviceWorker" in navigator && import.meta.env.PROD) {
    navigator.serviceWorker.register("./sw.js").catch(() => {});
  }
}

boot();
