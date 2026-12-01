import { describe, expect, it, vi, afterEach } from "vitest";
import { Game, formatClock, describeResult } from "./game";
import { seasonFor, resolveTheme, THEMES } from "./themes";
import { PIECE_SETS } from "./pieceArt";

afterEach(() => vi.useRealTimers());

describe("Game", () => {
  it("plays legal moves and rejects illegal ones", () => {
    const g = new Game({ white: { name: "A" }, black: { name: "B" }, tc: null });
    expect(g.move({ from: "e2", to: "e4" })).not.toBeNull();
    expect(g.move({ from: "e2", to: "e4" })).toBeNull();
    expect(g.turn).toBe("b");
  });

  it("detects fool's mate", () => {
    const g = new Game({ white: { name: "A" }, black: { name: "B" }, tc: null });
    for (const [from, to] of [["f2", "f3"], ["e7", "e5"], ["g2", "g4"], ["d8", "h4"]]) g.move({ from, to });
    expect(g.result).toEqual({ winner: "b", reason: "checkmate" });
    expect(describeResult(g.result!, "A", "B")).toBe("B wins by checkmate");
  });

  it("runs clocks with increment, first move free, and flags on timeout", () => {
    vi.useFakeTimers();
    vi.setSystemTime(0);
    const g = new Game({ white: { name: "A" }, black: { name: "B" }, tc: { initial: 60, increment: 2 } });
    vi.setSystemTime(10_000);
    g.move({ from: "e2", to: "e4" }); // free
    expect(g.clock.w).toBe(60_000);
    vi.setSystemTime(15_000);
    g.move({ from: "e7", to: "e5" }); // black spent 5s, +2
    expect(g.clock.b).toBe(57_000);
    vi.setSystemTime(15_000 + 60_001);
    expect(g.checkFlag()).toBe(true);
    expect(g.result).toEqual({ winner: "b", reason: "timeout" });
  });

  it("round-trips through a snapshot", () => {
    const g = new Game({ white: { name: "A" }, black: { name: "B" }, tc: null });
    g.move({ from: "d2", to: "d4" });
    g.move({ from: "d7", to: "d5" });
    const r = Game.restore(g.snapshot());
    expect(r.chess.fen()).toBe(g.chess.fen());
  });
});

describe("formatClock", () => {
  it("formats minutes and tenths", () => {
    expect(formatClock(9 * 60_000 + 42_000)).toBe("09:42");
    expect(formatClock(8_400)).toBe("00:08.4");
    expect(formatClock(Infinity)).toBe("∞");
  });
});

describe("themes", () => {
  it("maps dates to seasons, wrapping winter across the new year", () => {
    expect(seasonFor(new Date(2026, 11, 1)).id).toBe("autumn");
    expect(seasonFor(new Date(2026, 11, 25)).id).toBe("winter");
    expect(seasonFor(new Date(2027, 0, 10)).id).toBe("winter");
    expect(seasonFor(new Date(2027, 3, 1)).id).toBe("spring");
    expect(seasonFor(new Date(2027, 6, 4)).id).toBe("summer");
  });

  it("resolves seasonal and fixed choices to real themes", () => {
    const fixed = resolveTheme({ mode: "fixed", theme: "pop-block", accent: "grape" });
    expect(fixed.theme.id).toBe("pop-block");
    expect(fixed.accent.id).toBe("grape");
    const s = resolveTheme({ mode: "season", theme: "", accent: "" }, new Date(2027, 0, 10));
    expect(s.theme.id).toBe("night-shift");
    expect(s.accent.id).toBe("cyan");
  });

  it("every theme defines the same token keys and a known piece set", () => {
    const keys = Object.keys(THEMES[0].tokens).sort();
    for (const t of THEMES) {
      expect(Object.keys(t.tokens).sort()).toEqual(keys);
      expect(PIECE_SETS[t.pieces]).toBeDefined();
      expect(Object.keys(PIECE_SETS[t.pieces]).sort()).toEqual(["B", "K", "N", "P", "Q", "R"]);
    }
  });
});
