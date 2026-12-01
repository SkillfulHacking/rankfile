import type { Move, Square } from "chess.js";
import { PIECE_SETS, type PieceSetId, type PieceType } from "./pieceArt";
import type { Color, Game } from "./game";
import { h, svgUse } from "./dom";

const FILES = "abcdefgh";
const NAMES: Record<string, string> = { k: "king", q: "queen", r: "rook", b: "bishop", n: "knight", p: "pawn" };

/** Inject every piece set once as an SVG sprite; boards reference symbols by id. */
export function injectPieceSprites(): void {
  if (document.getElementById("piece-sprites")) return;
  const symbols = Object.entries(PIECE_SETS)
    .flatMap(([set, pieces]) => Object.entries(pieces).map(([t, body]) => `<symbol id="${set}-${t}" viewBox="0 0 45 45">${body}</symbol>`))
    .join("");
  const holder = document.createElement("div");
  holder.innerHTML = `<svg id="piece-sprites" width="0" height="0" style="position:absolute" aria-hidden="true">${symbols}</svg>`;
  document.body.prepend(holder.firstElementChild!);
}

export function pieceHref(set: PieceSetId, type: PieceType): string {
  return `#${set}-${type}`;
}

export interface BoardOptions {
  game: Game;
  orientation: Color;
  /** Which colors the local user may move. Hot-seat: both. Online: one. */
  movable: () => Color[];
  pieceSet: () => PieceSetId;
  showCoords: () => boolean;
  onMove: (from: Square, to: Square, promotion?: string) => void;
}

export class Board {
  el: HTMLElement;
  private grid: HTMLElement;
  private selected: Square | null = null;
  private targets: Move[] = [];
  private drag: { from: Square; ghost: SVGSVGElement; pointerId: number; moved: boolean } | null = null;
  orientation: Color;

  constructor(private opts: BoardOptions) {
    this.orientation = opts.orientation;
    this.grid = h("div", { class: "board-grid", role: "grid", "aria-label": "Chess board" });
    this.el = h("div", { class: "board-frame" }, this.grid);
    this.grid.addEventListener("pointerdown", (e) => this.onPointerDown(e));
    window.addEventListener("pointermove", (e) => this.onPointerMove(e));
    window.addEventListener("pointerup", (e) => this.onPointerUp(e));
    this.render();
  }

  flip(): void {
    this.orientation = this.orientation === "w" ? "b" : "w";
    this.render();
  }

  clearSelection(): void {
    this.selected = null;
    this.targets = [];
  }

  private squaresInOrder(): Square[] {
    const out: Square[] = [];
    for (let r = 0; r < 8; r++)
      for (let f = 0; f < 8; f++) {
        const file = this.orientation === "w" ? f : 7 - f;
        const rank = this.orientation === "w" ? 8 - r : r + 1;
        out.push((FILES[file] + rank) as Square);
      }
    return out;
  }

  render(): void {
    const { game } = this.opts;
    const set = this.opts.pieceSet();
    const last = game.lastMove;
    const inCheck = game.chess.inCheck();
    const targetMap = new Map(this.targets.map((m) => [m.to, m]));
    const coords = this.opts.showCoords();
    const squares = this.squaresInOrder();
    const frag = document.createDocumentFragment();
    squares.forEach((sq, i) => {
      const r = Math.floor(i / 8);
      const f = i % 8;
      const fileIdx = FILES.indexOf(sq[0]);
      const rank = Number(sq[1]);
      const light = (fileIdx + rank) % 2 === 0; // a1 is dark, h1 is light
      const piece = game.chess.get(sq);
      const cls = ["sq", light ? "light" : "dark"];
      if (last && (last.from === sq || last.to === sq)) cls.push("last");
      if (this.selected === sq) cls.push("selected");
      if (piece && piece.type === "k" && piece.color === game.turn && inCheck) cls.push("check");
      const target = targetMap.get(sq);
      if (target) cls.push(target.captured ? "capture" : "legal");
      const label = `${sq}${piece ? `, ${piece.color === "w" ? "white" : "black"} ${NAMES[piece.type]}` : ""}`;
      const btn = h("button", { class: cls.join(" "), "data-sq": sq, "aria-label": label, type: "button" });
      if (piece) {
        const svg = svgUse(pieceHref(set, piece.type.toUpperCase() as PieceType), `piece ${piece.color}`);
        if (this.drag?.from === sq && this.drag.moved) svg.classList.add("lifted");
        btn.appendChild(svg);
      }
      if (target) btn.appendChild(h("span", { class: "hint", "aria-hidden": "true" }));
      if (coords && f === 0) btn.appendChild(h("span", { class: "coord rank", "aria-hidden": "true" }, String(rank)));
      if (coords && r === 7) btn.appendChild(h("span", { class: "coord file", "aria-hidden": "true" }, sq[0]));
      frag.appendChild(btn);
    });
    this.grid.replaceChildren(frag);
  }

  private squareAt(x: number, y: number): Square | null {
    const el = document.elementFromPoint(x, y)?.closest<HTMLElement>("[data-sq]");
    return el && this.grid.contains(el) ? (el.dataset.sq as Square) : null;
  }

  private canMovePieceOn(sq: Square): boolean {
    const p = this.opts.game.chess.get(sq);
    return !!p && p.color === this.opts.game.turn && this.opts.movable().includes(p.color) && !this.opts.game.over;
  }

  private select(sq: Square | null): void {
    this.selected = sq;
    this.targets = sq ? this.opts.game.legalFrom(sq) : [];
    this.render();
  }

  private tryMove(to: Square): boolean {
    const from = this.selected;
    if (!from) return false;
    const candidates = this.targets.filter((m) => m.to === to);
    if (!candidates.length) return false;
    this.clearSelection();
    if (candidates.some((m) => m.promotion)) {
      promotionPicker(this.opts.game.turn, this.opts.pieceSet()).then((p) => {
        if (p) this.opts.onMove(from, to, p);
        else this.render();
      });
    } else this.opts.onMove(from, to);
    return true;
  }

  private onPointerDown(e: PointerEvent): void {
    if (e.button !== 0) return;
    const sq = this.squareAt(e.clientX, e.clientY);
    if (!sq) return;
    if (this.selected && sq !== this.selected && this.tryMove(sq)) return;
    if (this.canMovePieceOn(sq)) {
      e.preventDefault();
      this.select(sq);
      const ghost = svgUse(pieceHref(this.opts.pieceSet(), this.opts.game.chess.get(sq)!.type.toUpperCase() as PieceType), `piece drag-ghost ${this.opts.game.turn}`);
      const size = this.grid.getBoundingClientRect().width / 8;
      ghost.style.width = ghost.style.height = `${size}px`;
      this.drag = { from: sq, ghost, pointerId: e.pointerId, moved: false };
      this.positionGhost(e);
    } else {
      this.select(null);
    }
  }

  private positionGhost(e: PointerEvent): void {
    if (!this.drag) return;
    const s = parseFloat(this.drag.ghost.style.width);
    this.drag.ghost.style.transform = `translate(${e.clientX - s / 2}px, ${e.clientY - s / 2}px)`;
  }

  private onPointerMove(e: PointerEvent): void {
    if (!this.drag || e.pointerId !== this.drag.pointerId) return;
    if (!this.drag.moved) {
      this.drag.moved = true;
      document.body.appendChild(this.drag.ghost);
      this.render();
    }
    this.positionGhost(e);
  }

  private onPointerUp(e: PointerEvent): void {
    if (!this.drag || e.pointerId !== this.drag.pointerId) return;
    const { moved, ghost, from } = this.drag;
    this.drag = null;
    ghost.remove();
    if (!moved) return; // a click: keep the selection for click-to-move
    const to = this.squareAt(e.clientX, e.clientY);
    if (to && to !== from && this.tryMove(to)) return;
    this.render();
  }
}

function promotionPicker(color: Color, set: PieceSetId): Promise<string | null> {
  return new Promise((resolve) => {
    const done = (v: string | null) => {
      dlg.close();
      dlg.remove();
      resolve(v);
    };
    const opts = (["Q", "R", "B", "N"] as PieceType[]).map((t) =>
      h("button", { class: "promo-option", type: "button", "aria-label": `Promote to ${NAMES[t.toLowerCase()]}`, onclick: () => done(t.toLowerCase()) }, svgUse(pieceHref(set, t), `piece ${color}`)),
    );
    const dlg = h("dialog", { class: "modal promo", "aria-label": "Choose promotion" }, h("p", { class: "eyebrow" }, "PROMOTE TO"), h("div", { class: "promo-row" }, opts));
    dlg.addEventListener("cancel", () => done(null));
    document.body.appendChild(dlg);
    dlg.showModal();
  });
}
