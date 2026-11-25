import { describe, expect, it } from "vitest";
import type { Board } from "../api/api.gen";
import type { Card } from "../api/model.gen";
import { boardOrder, findCard, moveCardInBoard } from "./board";

const card = (id: number, over: Partial<Card> = {}): Card => ({
  id, workspaceId: 1, title: `card ${id}`, summary: "", kind: "security", verdict: "worth_implementing",
  confidence: 0.8, column: "new", evidence: [], sourceUrl: "", createdAt: "", updatedAt: "", ...over,
});

const board = (cards: Card[]): Board => ({
  workspace: { id: 1, owner: "njts", repo: "omnidelta-demo", createdAt: "", mapState: "mapped", reportOnly: false, watching: true, autoUpdate: false },
  columns: (["new", "needs_you", "do_it", "in_review", "done", "dismissed"] as const).map((key) => ({
    key, label: key, cards: cards.filter((c) => c.column === key),
  })),
});

describe("moveCardInBoard", () => {
  it("moves a card and keeps board order in the target column", () => {
    const b = board([card(1), card(2, { column: "do_it", verdict: "ignore" }), card(3, { column: "do_it", verdict: "breaking" })]);
    const next = moveCardInBoard(b, 1, "do_it");
    expect(next.columns[0]?.cards).toEqual([]);
    expect(next.columns[2]?.cards.map((c) => c.id)).toEqual([3, 1, 2]);
    expect(findCard(next, 1)?.column).toBe("do_it");
  });

  it("returns the same board for a missing card or the same column", () => {
    const b = board([card(1)]);
    expect(moveCardInBoard(b, 9, "done")).toBe(b);
    expect(moveCardInBoard(b, 1, "new")).toBe(b);
  });
});

describe("boardOrder", () => {
  it("puts urgent verdicts first, then the nearest deadline", () => {
    const cards = [
      card(1, { verdict: "act_by_date", deadline: "2026-12-15T00:00:00Z" }),
      card(2, { verdict: "act_by_date", deadline: "2026-12-01T00:00:00Z" }),
      card(3, { verdict: "breaking" }),
      card(4, { verdict: "act_by_date" }),
    ];
    expect(cards.sort(boardOrder).map((c) => c.id)).toEqual([3, 2, 1, 4]);
  });
});
