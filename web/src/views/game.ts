import type { Square } from "chess.js";
import { App, Route, sound } from "../app";
import { Board } from "../board";
import { h, icon, toast } from "../dom";
import { Game, TIME_CONTROLS, describeResult, formatClock, type Color, type GameSnapshot, type TimeControl } from "../game";
import { loadLocalGame, saveLocalGame } from "../store";
import type { OnlineGame, ServerMsg } from "../relay";

interface Ctx {
  app: App;
  game: Game;
  mode: "local" | "online";
  myColor: Color | null; // online only
  board: Board;
  els: { panel: HTMLElement; caption: HTMLElement };
  drawOfferFrom: Color | null;
}

function tcLabel(tc: TimeControl | null): string {
  return tc ? `${tc.initial / 60}+${tc.increment}` : "NO CLOCK";
}

/** Shared Signal-layout game screen for hot-seat and online games. */
function buildGameScreen(ctx: Omit<Ctx, "board" | "els" | "drawOfferFrom">): { screen: HTMLElement; ctx: Ctx } {
  const c = ctx as Ctx;
  c.drawOfferFrom = null;
  const { app, game } = ctx;
  const movable = (): Color[] => (c.mode === "local" ? ["w", "b"] : c.myColor ? [c.myColor] : []);
  c.board = new Board({
    game,
    orientation: c.mode === "online" && c.myColor ? c.myColor : "w",
    movable,
    pieceSet: () => app.pieceSet,
    showCoords: () => app.settings.showCoords,
    onMove: (from, to, promotion) => onLocalMove(c, from, to, promotion),
  });
  const caption = h("div", { class: "board-caption" });
  const panel = h("section", { class: "side-panel", "aria-label": "Game information" });
  c.els = { panel, caption };
  const screen = h("div", { class: "game-screen" }, h("section", { class: "board-col" }, caption, c.board.el), panel);

  const unsub = game.onChange(() => {
    c.board.render();
    renderPanel(c);
    if (c.mode === "local") saveLocalGame(game.over ? null : game.snapshot());
  });
  const tick = setInterval(() => {
    updateClocks(c);
    if (c.mode === "local" && game.checkFlag()) sound.end();
    if (c.mode === "online" && game.tc && !game.over && game.timeLeft(game.turn) <= 0) app.relay?.send({ t: "flag", game: game.id });
  }, 100);
  app.onTeardown(() => {
    unsub();
    clearInterval(tick);
    if (c.mode === "local" && !game.over) saveLocalGame(game.snapshot());
  });
  renderPanel(c);
  return { screen, ctx: c };
}

function onLocalMove(c: Ctx, from: Square, to: Square, promotion?: string): void {
  const { game, app } = c;
  const ply = game.ply;
  const m = game.move({ from, to, promotion });
  if (!m) return c.board.render();
  if (app.settings.sounds) (m.captured ? sound.capture : sound.move)();
  if (game.over && app.settings.sounds) sound.end();
  if (c.mode === "online") {
    const ok = app.relay?.send({ t: "move", game: game.id, uci: from + to + (promotion ?? ""), ply: ply + 1 });
    if (!ok) {
      game.undo();
      toast("Not connected — move not sent");
    } else if (game.result && game.result.reason !== "timeout") {
      // Rule-based endings (mate, stalemate, draws) are reported by the player who made the final move.
      app.relay?.send({ t: "end", game: game.id, reason: game.result.reason });
    }
  } else if (app.settings.autoFlip && !game.over) {
    c.board.orientation = game.turn;
    c.board.render();
  }
}

function playerBlock(c: Ctx, color: Color, position: "top" | "bottom"): HTMLElement {
  const { game } = c;
  const p = color === "w" ? game.white : game.black;
  const you = c.mode === "online" ? c.myColor === color : false;
  let tag = color === "w" ? "WHITE" : "BLACK";
  if (c.mode === "local") tag = game.over ? tag : game.turn === color ? `${tag} · TO MOVE` : `${tag} · WAITING`;
  if (c.mode === "online") {
    const status = c.app.relay?.users.find((u) => u.id === p.id)?.status;
    tag = you ? `YOU — ${tag}` : `${(status ?? "offline").toUpperCase()} — ${tag}`;
  }
  const caps = game.captured()[color];
  return h(
    "div",
    { class: `player ${position} ${game.turn === color && !game.over ? "to-move" : ""}` },
    h(
      "div",
      { class: "player-id" },
      h("span", { class: "eyebrow" }, tag),
      h("span", { class: "player-name" }, p.name),
      caps.length ? h("span", { class: "captures mono", "aria-label": "Captured" }, caps.join(" ")) : null,
    ),
    h("span", { class: "clock", "data-clock": color }, formatClock(game.timeLeft(color))),
  );
}

function statusBar(c: Ctx): HTMLElement {
  const { game } = c;
  let text: string;
  const right: (HTMLElement | string)[] = [];
  if (game.result) {
    text = describeResult(game.result, game.white.name, game.black.name).toUpperCase();
  } else if (c.drawOfferFrom && c.mode === "online" && c.drawOfferFrom !== c.myColor) {
    text = "DRAW OFFERED";
    right.push(
      h("button", { class: "bar-btn", type: "button", onclick: () => replyDraw(c, true) }, "ACCEPT"),
      h("button", { class: "bar-btn", type: "button", onclick: () => replyDraw(c, false) }, "DECLINE"),
    );
  } else if (c.mode === "online") {
    text = game.turn === c.myColor ? "YOUR MOVE" : "WAITING FOR OPPONENT";
  } else {
    text = `${game.turn === "w" ? "WHITE" : "BLACK"} TO MOVE`;
  }
  if (!game.result && game.chess.inCheck()) text += " — CHECK";
  return h("div", { class: `status-bar ${game.result ? "ended" : ""}`, role: "status" }, h("span", {}, text), h("span", { class: "row" }, ...right));
}

function moveTable(c: Ctx): HTMLElement {
  const hist = c.game.history;
  const rows: HTMLElement[] = [];
  for (let i = 0; i < hist.length; i += 2) {
    const last = i + 1 >= hist.length - 1;
    rows.push(
      h(
        "li",
        { class: "move-row" },
        h("span", { class: "muted" }, String(i / 2 + 1).padStart(2, "0")),
        h("span", { class: i === hist.length - 1 ? "last-move" : "" }, hist[i].san),
        h("span", { class: last && hist[i + 1] ? "last-move" : "" }, hist[i + 1]?.san ?? ""),
      ),
    );
  }
  const list = h("ol", { class: "moves", "aria-label": "Moves" }, rows.length ? rows : h("li", { class: "move-row empty muted" }, "No moves yet"));
  requestAnimationFrame(() => (list.scrollTop = list.scrollHeight));
  return list;
}

function controls(c: Ctx): HTMLElement {
  const { game, app } = c;
  const btn = (label: string, onclick: () => void, cls = "", aria?: string) => h("button", { class: `ctl ${cls}`, type: "button", onclick, "aria-label": aria ?? null }, label);
  const flip = h("button", { class: "ctl icon-only", type: "button", "aria-label": "Flip board", onclick: () => c.board.flip() }, icon("flip"));
  if (c.mode === "local") {
    return h(
      "div",
      { class: "controls" },
      btn("NEW GAME", () => newLocalGameDialog(app)),
      btn("TAKEBACK", () => game.undo(), "", "Take back last move"),
      btn(game.over ? "—" : "RESIGN", () => !game.over && game.end({ winner: game.turn === "w" ? "b" : "w", reason: "resignation" }), "danger"),
      flip,
    );
  }
  const live = !game.over;
  return h(
    "div",
    { class: "controls" },
    btn(live ? "OFFER DRAW" : "LOBBY", () => (live ? (app.relay?.send({ t: "draw_offer", game: game.id }), toast("Draw offered")) : (location.hash = "#/lobby"))),
    btn(live ? "RESIGN" : "REMATCH", () => {
      if (live) {
        if (confirm("Resign this game?")) app.relay?.send({ t: "resign", game: game.id });
      } else {
        const opp = c.myColor === "w" ? game.black : game.white;
        if (opp.id) app.relay?.send({ t: "challenge", to: opp.id, tc: game.tc, color: c.myColor === "w" ? "b" : "w" }) && toast(`Rematch sent to ${opp.name}`);
      }
    }, live ? "danger" : ""),
    flip,
  );
}

function replyDraw(c: Ctx, accept: boolean): void {
  c.app.relay?.send({ t: "draw_reply", game: c.game.id, accept });
  c.drawOfferFrom = null;
  renderPanel(c);
}

function renderPanel(c: Ctx): void {
  const { game, board } = c;
  const bottom = board.orientation;
  const top: Color = bottom === "w" ? "b" : "w";
  c.els.caption.replaceChildren(
    h("span", {}, c.mode === "local" ? "LOCAL · HOT-SEAT" : `ONLINE · ${game.white.name} v ${game.black.name}`.toUpperCase()),
    h("span", {}, `${tcLabel(game.tc)} · CASUAL`),
  );
  c.els.panel.replaceChildren(playerBlock(c, top, "top"), moveTable(c), statusBar(c), playerBlock(c, bottom, "bottom"), controls(c));
}

function updateClocks(c: Ctx): void {
  for (const el of c.els.panel.querySelectorAll<HTMLElement>("[data-clock]")) {
    const color = el.dataset.clock as Color;
    const left = c.game.timeLeft(color);
    el.textContent = formatClock(left);
    el.classList.toggle("low", Number.isFinite(left) && left < 20_000 && !!c.game.tc);
  }
}

// ---------------- local (hot-seat) ----------------

export function newLocalGame(tc: TimeControl | null): Game {
  return new Game({ white: { name: "Player 1" }, black: { name: "Player 2" }, tc });
}

let localGame: Game | null = null;

export const playView = (app: App): HTMLElement => {
  if (!localGame) {
    const saved = loadLocalGame<GameSnapshot>();
    localGame = saved ? Game.restore(saved) : newLocalGame({ initial: 600, increment: 5 });
  }
  return buildGameScreen({ app, game: localGame, mode: "local", myColor: null }).screen;
};

export function timeControlPicker(initial: TimeControl | null, onPick: (tc: TimeControl | null) => void): HTMLElement {
  let current = TIME_CONTROLS.find((t) => JSON.stringify(t.tc) === JSON.stringify(initial)) ?? TIME_CONTROLS[2];
  const wrap = h("div", { class: "chips", role: "radiogroup", "aria-label": "Time control" });
  const draw = () =>
    wrap.replaceChildren(
      ...TIME_CONTROLS.map((t) =>
        h("button", { class: `chip ${t === current ? "on" : ""}`, type: "button", role: "radio", "aria-checked": String(t === current), onclick: () => ((current = t), onPick(t.tc), draw()) }, t.label),
      ),
    );
  draw();
  onPick(current.tc);
  return wrap;
}

function newLocalGameDialog(app: App): void {
  let tc: TimeControl | null = null;
  const dlg = h(
    "dialog",
    { class: "modal", "aria-label": "New local game" },
    h("p", { class: "eyebrow" }, "NEW GAME · HOT-SEAT"),
    h("h2", { class: "display" }, "Pass and play"),
    h("p", { class: "muted" }, "Both players share this screen. Works with no connection at all."),
    timeControlPicker(localGame?.tc ?? { initial: 600, increment: 5 }, (t) => (tc = t)),
    h(
      "div",
      { class: "row end" },
      h("button", { class: "btn", type: "button", onclick: () => dlg.close() }, "CANCEL"),
      h("button", { class: "btn primary", type: "button", onclick: () => { localGame = newLocalGame(tc); saveLocalGame(localGame.snapshot()); dlg.close(); app.route(); } }, "START"),
    ),
  );
  dlg.addEventListener("close", () => dlg.remove());
  document.body.appendChild(dlg);
  dlg.showModal();
}

// ---------------- online ----------------

function gameFromServer(g: OnlineGame): Game {
  const game = Game.restore(g);
  if (g.turnStartedAt !== null && !g.result) game.turnStartedAt = Date.now() - (g.serverNow - g.turnStartedAt);
  return game;
}

export const onlineGameView = async (app: App, route: Route): Promise<HTMLElement> => {
  const id = route.parts[1];
  const relay = app.relay;
  if (!relay?.me) {
    location.hash = "#/signin";
    return h("div");
  }
  let data: OnlineGame;
  try {
    data = (await relay.api<{ game: OnlineGame }>(`/api/games/${encodeURIComponent(id)}`)).game;
  } catch (e) {
    return h("div", { class: "empty-state" }, h("h2", { class: "display" }, "Game not found"), h("p", { class: "muted" }, String((e as Error).message)), h("a", { class: "btn", href: "#/lobby" }, "BACK TO LOBBY"));
  }
  const game = gameFromServer(data);
  const myColor: Color | null = data.white.id === relay.me.id ? "w" : data.black.id === relay.me.id ? "b" : null;
  const { screen, ctx } = buildGameScreen({ app, game, mode: "online", myColor });
  app.gameSink = (m: ServerMsg) => {
    if (!("game" in m)) return;
    const gid = typeof m.game === "string" ? m.game : m.game.id;
    if (gid !== game.id) return;
    switch (m.t) {
      case "move": {
        if (m.ply === game.ply) {
          game.clock = { ...m.clock };
          game.turnStartedAt = game.over ? null : Date.now();
          game.emit();
        } else if (m.ply === game.ply + 1) {
          const mv = game.move({ from: m.uci.slice(0, 2), to: m.uci.slice(2, 4), promotion: m.uci[4] }, { clock: m.clock });
          if (mv && app.settings.sounds) (mv.captured ? sound.capture : sound.move)();
          if (!mv) app.relay?.send({ t: "sync", game: game.id });
        } else app.relay?.send({ t: "sync", game: game.id });
        break;
      }
      case "game_state":
      case "game_start": {
        app.route();
        break;
      }
      case "game_end": {
        game.clock = { ...m.clock };
        if (m.result) game.end(m.result);
        if (app.settings.sounds) sound.end();
        break;
      }
      case "draw_offer":
        if (m.from !== myColor) {
          ctx.drawOfferFrom = m.from;
          game.emit();
        }
        break;
      case "draw_declined":
        toast("Draw declined");
        break;
    }
  };
  return screen;
};
