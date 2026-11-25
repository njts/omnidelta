import { describe, expect, it } from "vitest";
import type { AppUpdates, Update, Updates } from "../api/api.gen";
import type { Card } from "../api/model.gen";
import { boardItems, boardOrder, dropsFor, moveInUpdates } from "./board";

const card = (id: number, over: Partial<Card> = {}): Card => ({
  id,
  workspaceId: 1,
  title: `card ${id}`,
  summary: "",
  kind: "api_change",
  verdict: "worth_implementing",
  confidence: 0.8,
  column: "new",
  evidence: [],
  sourceUrl: "",
  createdAt: "",
  updatedAt: "2026-11-20T10:00:00Z",
  ...over,
});
const upd = (c: Card): Update => ({ card: c, name: c.dependency?.split(":")[1] ?? "dep" });

const app = (updates: Card[], closed: Card[] = [], reportOnly = false): AppUpdates => ({
  workspace: { id: 1, owner: "acme", repo: "shop", createdAt: "", mapState: "mapped", reportOnly, watching: true, autoUpdate: false },
  updates: updates.map(upd),
  closed: closed.map(upd),
  working: false,
});

const keysOf = (m: Map<string, { card: Card }[]>) => Object.fromEntries([...m].map(([k, v]) => [k, v.map((b) => b.card.id)]));

describe("boardItems", () => {
  it("places an upgrade once, in the column of the change being worked on", () => {
    const g = app([
      card(1, { dependency: "npm:axios", target: "1.0.0", column: "needs_you", verdict: "breaking" }),
      card(2, {
        dependency: "npm:axios",
        target: "1.0.0",
        column: "in_review",
        work: { id: 7, state: "done", step: "", prUrl: "u", startedAt: "" },
      }),
      card(3, { dependency: "npm:react", target: "19.0.0", column: "new" }),
    ]);
    expect(keysOf(boardItems([g]))).toEqual({ new: [3], needs_you: [], do_it: [], in_review: [2], done: [], dismissed: [] });
  });

  it("puts the newest closed updates first, done and skipped apart", () => {
    const g = app(
      [],
      [
        card(4, { dependency: "npm:a", target: "1", column: "done", updatedAt: "2026-11-01T00:00:00Z" }),
        card(5, { dependency: "npm:a", target: "1", column: "dismissed", updatedAt: "2026-11-03T00:00:00Z" }),
        card(6, { dependency: "npm:b", target: "1", column: "done", updatedAt: "2026-11-02T00:00:00Z" }),
      ],
    );
    const b = boardItems([g]);
    expect(b.get("done")?.map((x) => x.card.id)).toEqual([6, 4]);
    expect(b.get("dismissed")?.map((x) => x.card.id)).toEqual([5]);
  });
});

describe("dropsFor", () => {
  const item = (c: Card, reportOnly = false) => {
    const g = app([c], [], reportOnly);
    return { item: { key: "k", lead: g.updates[0]!, more: [] }, app: g, card: c };
  };
  it("lets an update go anywhere but where it is", () => {
    expect([...dropsFor(item(card(1))).keys()].sort()).toEqual(["dismissed", "do_it", "done", "needs_you"]);
  });
  it("keeps a running or merged update where Omnidelta put it", () => {
    expect(dropsFor(item(card(1, { column: "do_it", work: { id: 1, state: "running", step: "", startedAt: "" } }))).size).toBe(0);
    expect(
      dropsFor(item(card(1, { column: "done", work: { id: 1, state: "done", step: "", prState: "merged", startedAt: "" } }))).size,
    ).toBe(0);
  });
  it("offers an open pull request Done and Skipped only", () => {
    const pr = card(1, { column: "in_review", work: { id: 1, state: "done", step: "", prUrl: "u", prState: "open", startedAt: "" } });
    expect([...dropsFor(item(pr)).keys()].sort()).toEqual(["dismissed", "done"]);
  });
  it("never starts an update on a repo watched in report-only mode", () => {
    expect(dropsFor(item(card(1), true)).has("do_it")).toBe(false);
  });
});

describe("moveInUpdates", () => {
  const data = (cards: Card[]): Updates => ({ apps: [app(cards)], upToDate: [], watching: 1 });
  const columns = (u: Updates) => Object.fromEntries(u.apps[0]!.updates.map((x) => [x.card.id, x.card.column]));

  it("moves the other changes of the upgrade along", () => {
    const u = data([
      card(1, { dependency: "npm:axios", target: "1.0.0", column: "needs_you" }),
      card(2, { dependency: "npm:axios", target: "1.0.0", column: "new" }),
      card(3, { dependency: "npm:axios", target: "1.1.0", column: "new" }),
    ]);
    expect(columns(moveInUpdates(u, 1, "dismissed"))).toEqual({ 1: "dismissed", 2: "dismissed", 3: "new" });
  });

  it("starts only the card itself into Updating, and shows it running", () => {
    const u = data([card(1, { dependency: "npm:axios", target: "1.0.0" }), card(2, { dependency: "npm:axios", target: "1.0.0" })]);
    const next = moveInUpdates(u, 1, "do_it");
    expect(columns(next)).toEqual({ 1: "do_it", 2: "new" });
    expect(next.apps[0]!.updates[0]!.card.work?.state).toBe("running");
  });

  it("returns the same data for a missing card or the same column", () => {
    const u = data([card(1)]);
    expect(moveInUpdates(u, 9, "done")).toBe(u);
    expect(moveInUpdates(u, 1, "new")).toBe(u);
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
