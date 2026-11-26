import { describe, expect, it } from "vitest";
import type { AppUpdates, Update } from "../api/api.gen";
import type { Card, Work } from "../api/model.gen";
import { askingItems, departureStatus, departures, runningItems } from "./agent";

const card = (over: Partial<Card>): Card => ({
  id: 1,
  workspaceId: 1,
  title: "t",
  summary: "",
  kind: "api_change",
  verdict: "worth_implementing",
  confidence: 0.9,
  column: "new",
  evidence: [],
  sourceUrl: "",
  createdAt: "",
  updatedAt: "2026-11-20T00:00:00Z",
  ...over,
});
const work = (over: Partial<Work>): Work => ({ id: 1, state: "done", step: "", startedAt: "2026-11-25T00:00:00Z", ...over });
const u = (c: Card): Update => ({ card: c, name: c.dependency?.split(":")[1] ?? "x" });
const app = (id: number, cards: Card[], over: Partial<AppUpdates["workspace"]> = {}): AppUpdates => ({
  workspace: {
    id,
    owner: "acme",
    repo: `app${id}`,
    createdAt: "",
    mapState: "mapped",
    reportOnly: false,
    watching: true,
    autoUpdate: true,
    ...over,
  },
  updates: cards.filter((c) => c.column !== "done" && c.column !== "dismissed").map(u),
  closed: cards.filter((c) => c.column === "done" || c.column === "dismissed").map(u),
  working: false,
});

const groups = [
  app(1, [
    card({
      id: 1,
      dependency: "npm:a",
      target: "2",
      column: "do_it",
      work: work({ state: "running", step: "Running api after the change", startedAt: "2026-11-26T04:00:00Z" }),
    }),
    card({ id: 2, dependency: "npm:b", target: "2", column: "needs_you", updatedAt: "2026-11-21T00:00:00Z" }),
    card({ id: 3, dependency: "npm:c", target: "2", column: "new", verdict: "breaking" }),
    card({
      id: 4,
      dependency: "npm:d",
      target: "2",
      column: "done",
      work: work({ prState: "merged", finishedAt: "2026-11-26T03:00:00Z" }),
    }),
  ]),
  app(2, [card({ id: 9, dependency: "npm:z", target: "2", column: "needs_you" })], { reportOnly: true }),
];

describe("the agent's page", () => {
  it("finds what is running", () => {
    expect(runningItems(groups).map((b) => b.card.id)).toEqual([1]);
  });

  it("asks only about what is unsure, held or failed when the app updates itself, never about others' repos", () => {
    expect(askingItems(groups).map((b) => b.card.id)).toEqual([2]);
    const manual = [
      app(
        1,
        groups[0]!.updates.map((x) => x.card),
        { autoUpdate: false },
      ),
    ];
    expect(
      askingItems(manual)
        .map((b) => b.card.id)
        .sort(),
    ).toEqual([2, 3]);
  });

  it("lists departures by when they last moved", () => {
    expect(departures(groups).map((b) => b.card.id)).toEqual([1, 4, 2, 3]);
  });

  it("names each status as a departure board would", () => {
    const words = departures(groups).map((b) => departureStatus(b).word);
    expect(words).toEqual(["Testing", "Merged", "Needs you", "To do"]);
  });
});
