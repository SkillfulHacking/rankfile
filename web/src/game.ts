import { Chess, type Move, type Square } from "chess.js";

export type Color = "w" | "b";
export interface TimeControl {
  /** Seconds per side. */
  initial: number;
  /** Seconds added after each move. */
  increment: number;
}
export interface Player {
  id?: string;
  name: string;
}
export interface Result {
  winner: Color | null;
  reason: "checkmate" | "resignation" | "timeout" | "stalemate" | "agreement" | "repetition" | "fifty-move" | "insufficient" | "abandoned";
}

export interface GameSnapshot {
  id: string;
  moves: string[]; // UCI
  white: Player;
  black: Player;
  tc: TimeControl | null;
  clock: { w: number; b: number };
  result: Result | null;
}

const now = () => Date.now();

export function toUci(m: Pick<Move, "from" | "to" | "promotion">): string {
  return m.from + m.to + (m.promotion ?? "");
}

export class Game {
  readonly id: string;
  chess = new Chess();
  white: Player;
  black: Player;
  tc: TimeControl | null;
  /** Milliseconds remaining at the start of the current turn. */
  clock: { w: number; b: number };
  /** Wall time when the side to move started thinking; null before the first move or when stopped. */
  turnStartedAt: number | null = null;
  result: Result | null = null;
  private listeners = new Set<() => void>();

  constructor(opts: { id?: string; white: Player; black: Player; tc: TimeControl | null }) {
    this.id = opts.id ?? crypto.randomUUID();
    this.white = opts.white;
    this.black = opts.black;
    this.tc = opts.tc;
    const ms = (opts.tc?.initial ?? 0) * 1000;
    this.clock = { w: ms, b: ms };
  }

  static restore(s: GameSnapshot): Game {
    const g = new Game({ id: s.id, white: s.white, black: s.black, tc: s.tc });
    for (const uci of s.moves) g.chess.move({ from: uci.slice(0, 2), to: uci.slice(2, 4), promotion: uci[4] });
    g.clock = { ...s.clock };
    g.result = s.result;
    return g;
  }

  snapshot(): GameSnapshot {
    this.settleClock();
    return {
      id: this.id,
      moves: this.chess.history({ verbose: true }).map(toUci),
      white: this.white,
      black: this.black,
      tc: this.tc,
      clock: { ...this.clock },
      result: this.result,
    };
  }

  onChange(fn: () => void): () => void {
    this.listeners.add(fn);
    return () => this.listeners.delete(fn);
  }
  emit(): void {
    for (const fn of this.listeners) fn();
  }

  get turn(): Color {
    return this.chess.turn();
  }
  get ply(): number {
    return this.chess.history().length;
  }
  get history(): Move[] {
    return this.chess.history({ verbose: true });
  }
  get lastMove(): Move | undefined {
    const h = this.history;
    return h[h.length - 1];
  }
  get over(): boolean {
    return this.result !== null;
  }

  legalFrom(sq: Square): Move[] {
    if (this.over) return [];
    return this.chess.moves({ square: sq, verbose: true });
  }

  /** Remaining ms for a side right now (counts down live for the side to move). */
  timeLeft(c: Color): number {
    if (!this.tc) return Infinity;
    let t = this.clock[c];
    if (c === this.turn && this.turnStartedAt !== null && !this.over) t -= now() - this.turnStartedAt;
    return Math.max(0, t);
  }

  /** Fold elapsed time into the stored clock (used before snapshots). */
  private settleClock(): void {
    if (!this.tc || this.turnStartedAt === null || this.over) return;
    const t = now();
    this.clock[this.turn] -= t - this.turnStartedAt;
    this.turnStartedAt = t;
  }

  /** Apply a move. Returns the move or null when illegal. `remote` clocks come from the relay for online games. */
  move(input: { from: string; to: string; promotion?: string }, remote?: { clock: { w: number; b: number } }): Move | null {
    if (this.over) return null;
    const mover = this.turn;
    let m: Move;
    try {
      m = this.chess.move(input);
    } catch {
      return null;
    }
    if (this.tc) {
      if (remote) {
        this.clock = { ...remote.clock };
      } else if (this.turnStartedAt !== null) {
        this.clock[mover] -= now() - this.turnStartedAt;
        this.clock[mover] += this.tc.increment * 1000;
      }
      // Clocks start once both sides have moved once (first move is free).
      this.turnStartedAt = this.ply >= 1 ? now() : null;
      if (this.clock[mover] <= 0) this.result = { winner: mover === "w" ? "b" : "w", reason: "timeout" };
    }
    this.checkEnd();
    this.emit();
    return m;
  }

  undo(): void {
    if (this.ply === 0) return;
    this.chess.undo();
    this.result = null;
    if (this.tc) this.turnStartedAt = this.ply >= 1 ? now() : null;
    this.emit();
  }

  /** Called on a timer: ends the game when the side to move runs out. */
  checkFlag(): boolean {
    if (!this.tc || this.over) return false;
    if (this.timeLeft(this.turn) <= 0) {
      this.clock[this.turn] = 0;
      this.end({ winner: this.turn === "w" ? "b" : "w", reason: "timeout" });
      return true;
    }
    return false;
  }

  end(r: Result): void {
    if (this.over) return;
    this.settleClock();
    this.result = r;
    this.turnStartedAt = null;
    this.emit();
  }

  private checkEnd(): void {
    if (this.result) return;
    const c = this.chess;
    if (c.isCheckmate()) this.result = { winner: this.turn === "w" ? "b" : "w", reason: "checkmate" };
    else if (c.isStalemate()) this.result = { winner: null, reason: "stalemate" };
    else if (c.isInsufficientMaterial()) this.result = { winner: null, reason: "insufficient" };
    else if (c.isThreefoldRepetition()) this.result = { winner: null, reason: "repetition" };
    else if (c.isDrawByFiftyMoves()) this.result = { winner: null, reason: "fifty-move" };
    if (this.result) this.turnStartedAt = null;
  }

  /** Captured pieces per side, derived from history. */
  captured(): { w: string[]; b: string[] } {
    const out = { w: [] as string[], b: [] as string[] };
    for (const m of this.history) if (m.captured) out[m.color].push(m.captured.toUpperCase());
    return out;
  }
}

export function formatClock(ms: number): string {
  if (!Number.isFinite(ms)) return "∞";
  const total = Math.ceil(ms / 1000);
  if (ms < 10_000) {
    const s = Math.max(0, ms) / 1000;
    return `00:${s.toFixed(1).padStart(4, "0")}`;
  }
  const m = Math.floor(total / 60);
  const s = total % 60;
  return `${String(m).padStart(2, "0")}:${String(s).padStart(2, "0")}`;
}

export function describeResult(r: Result, white: string, black: string): string {
  const reason: Record<Result["reason"], string> = {
    checkmate: "by checkmate",
    resignation: "by resignation",
    timeout: "on time",
    stalemate: "Stalemate",
    agreement: "Draw agreed",
    repetition: "Threefold repetition",
    "fifty-move": "Fifty-move rule",
    insufficient: "Insufficient material",
    abandoned: "by abandonment",
  };
  if (!r.winner) return `${reason[r.reason]} — draw`;
  return `${r.winner === "w" ? white : black} wins ${reason[r.reason]}`;
}

export const TIME_CONTROLS: { label: string; tc: TimeControl | null }[] = [
  { label: "3+2", tc: { initial: 180, increment: 2 } },
  { label: "5+0", tc: { initial: 300, increment: 0 } },
  { label: "10+5", tc: { initial: 600, increment: 5 } },
  { label: "15+10", tc: { initial: 900, increment: 10 } },
  { label: "∞", tc: null },
];
