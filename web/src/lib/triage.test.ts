import { describe, expect, it } from "vitest";
import type { AppUpdates, Update } from "../api/api.gen";
import type { Card, Work } from "../api/model.gen";
import { percent } from "./format";
import { appSummary, tierChip, tierOf, triage, waitingItems } from "./triage";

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
  updatedAt: "",
  ...over,
});
const work = (over: Partial<Work>): Work => ({ id: 1, state: "done", step: "", startedAt: "", ...over });
const pr = (over: Partial<Work> = {}) => work({ prUrl: "https://github.com/a/b/pull/1", prNumber: 1, prState: "open", ...over });
const u = (c: Card): Update => ({ card: c, name: c.dependency?.split(":")[1] ?? "x" });
const app = (id: number, cards: Card[], over: Partial<AppUpdates["workspace"]> = {}): AppUpdates => ({
  workspace: { id, owner: "acme", repo: `app${id}`, createdAt: "", mapState: "mapped", reportOnly: false, watching: true, autoUpdate: false, ...over },
  updates: cards.map(u),
  working: false,
});
const dep = (id: number, over: Partial<Card>) => card({ id, dependency: `npm:d${id}`, target: "2", ...over });

describe("triage", () => {
  const mine = app(1, [
    dep(1, { column: "do_it", work: work({ state: "running", step: "Running api" }) }),
    dep(2, { column: "in_review", work: pr({ testsPassed: false }) }),
    dep(3, { column: "needs_you", work: pr({ testsPassed: true }) }),
    dep(4, { verdict: "breaking" }),
    dep(5, { column: "do_it", work: work({ state: "failed", error: "boom" }) }),
    dep(6, { column: "needs_you", verdict: "breaking", confidence: 0.48 }),
    dep(7, { kind: "feature" }),
    dep(8, { column: "needs_you", verdict: "ignore", confidence: 0.62 }),
    dep(9, { column: "in_review", work: pr() }),
  ]);
  const t = triage([mine, app(2, [dep(20, { verdict: "breaking" })], { reportOnly: true })]);
  const ids = (list: { card: Card }[]) => list.map((b) => b.card.id);

  it("sorts what waits for you by what it asks", () => {
    expect(ids(t.running)).toEqual([1]);
    // Tests passed first, then no tests, then failed tests.
    expect(ids(t.tiers.review)).toEqual([3, 9, 2]);
    expect(ids(t.tiers.update)).toEqual([4]);
    expect(ids(t.tiers.failed)).toEqual([5]);
    expect(ids(t.tiers.unsure)).toEqual([6]);
    expect(ids(t.tiers.later)).toEqual([7]);
    expect(ids(t.tiers.nothing)).toEqual([8]);
  });
  it("counts what to act on now apart from what can wait, and leaves out repos of others", () => {
    expect(t.now).toBe(5);
    expect(t.waiting).toBe(8);
    expect(ids(waitingItems(t))).toEqual([3, 9, 2, 4, 5, 6, 7, 8]);
  });
  it("leaves to an app that updates itself what it will do on its own", () => {
    const auto = triage([
      app(3, [dep(1, { verdict: "breaking" }), dep(2, { column: "needs_you", confidence: 0.5 }), dep(3, { column: "in_review", work: pr({ testsPassed: true }) })], {
        autoUpdate: true,
      }),
    ]);
    expect(ids(auto.queued)).toEqual([1, 3]);
    expect(ids(auto.tiers.unsure)).toEqual([2]);
    expect(auto.now).toBe(0);
  });
  it("says on each row's chip what matters for its tier", () => {
    const chip = (id: number) => {
      const b = waitingItems(t).find((x) => x.card.id === id)!;
      const tier = tierOf(b);
      if (tier === "running" || tier === "queued") throw new Error("not waiting");
      return tierChip(b, tier, percent);
    };
    expect(chip(3)).toEqual({ tone: "done", label: "Tests passed" });
    expect(chip(2)).toEqual({ tone: "failure", label: "Tests failed" });
    expect(chip(9)).toEqual({ tone: "quiet", label: "No tests ran" });
    expect(chip(4)).toEqual({ tone: "attention", label: "Breaking change" });
    expect(chip(6)).toEqual({ tone: "attention", label: "Not sure, 48%" });
    expect(chip(8)).toEqual({ tone: "quiet", label: "Ignore, 62%" });
  });
});

describe("appSummary", () => {
  const g = app(1, [dep(1, { verdict: "breaking" }), dep(2, { column: "needs_you", confidence: 0.5 })]);
  const a = { repo: { owner: "acme", name: "app1" }, workspace: g.workspace, updates: 2, needsYou: 2, working: false } as never;
  it("says what to do now and what can wait", () => {
    expect(appSummary(a, g)).toBe("1 to do now, 1 can wait");
    expect(appSummary(a, app(1, [dep(2, { column: "needs_you", confidence: 0.5 })]))).toBe("Nothing to do now, 1 can wait");
  });
  it("falls back to how the app stands", () => {
    expect(appSummary({ ...(a as object), updates: 0 } as never, undefined)).toBe("Reading the repo");
  });
});
