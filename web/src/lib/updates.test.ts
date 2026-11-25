import { describe, expect, it } from "vitest";
import type { App, Update } from "../api/api.gen";
import type { Card, Work } from "../api/model.gen";
import { activityText, appLine, changeText, dayLabel, groupUpdates, itemState, rowState, runSteps, sureText } from "./updates";

const card = (over: Partial<Card> = {}): Card => ({
  id: 1, workspaceId: 1, title: "t", summary: "", kind: "api_change", verdict: "breaking", confidence: 0.8,
  column: "new", evidence: [], sourceUrl: "", createdAt: "", updatedAt: "", ...over,
});
const work = (over: Partial<Work>): Work => ({ id: 1, state: "done", step: "", startedAt: "", ...over });

describe("rowState", () => {
  const now = new Date("2026-11-25T00:00:00Z");
  it("says what asks for action in orange words, failures in red, and offers one action", () => {
    expect(rowState(card(), now)).toEqual({ tone: "attention", label: "Breaking change", action: "update" });
    expect(rowState(card({ verdict: "act_by_date", deadline: "2024-10-07T00:00:00Z" }), now).label).toBe("Overdue since 7 Oct 2024");
    expect(rowState(card({ column: "needs_you" }), now)).toMatchObject({ tone: "attention", label: "Not sure" });
    expect(rowState(card({ work: work({ state: "running", step: "Running the tests" }) }), now)).toEqual({
      tone: "working", label: "Updating", action: "none", step: "Running the tests",
    });
    expect(rowState(card({ work: work({ state: "failed" }) }), now)).toMatchObject({ tone: "failure", action: "retry" });
    expect(rowState(card({ column: "in_review", work: work({ prUrl: "u", prState: "open" }) }), now)).toMatchObject({ label: "Pull request open", action: "review" });
    expect(rowState(card({ column: "needs_you", work: work({ prUrl: "u" }) }), now)).toMatchObject({ label: "Needs your review", tone: "attention" });
    expect(rowState(card({ verdict: "worth_implementing", kind: "deprecation" }), now)).toMatchObject({ tone: "quiet", label: "Deprecated" });
  });
  it("counts the vulnerabilities the code reaches", () => {
    const f = (reach: "reachable" | "not_reachable") => ({ id: "x", summary: "", url: "", reach, reachP: 0.9 });
    expect(rowState(card({ kind: "security", verdict: "worth_implementing", findings: [f("reachable"), f("reachable"), f("not_reachable")] }), now).label).toBe("2 vulnerabilities in use");
    expect(rowState(card({ kind: "security", verdict: "worth_implementing", findings: [f("not_reachable")] }), now)).toMatchObject({ tone: "quiet", label: "Vulnerable version" });
  });
});

describe("changeText and sureText", () => {
  const u = (current?: string, target?: string): Update => ({ card: card({ target }), name: "openai", current });
  it("shows the version change in a few characters", () => {
    expect(changeText(u("0.28.1", "1.0.0"))).toBe("0.28.1 → 1.0.0");
    expect(changeText(u("v4.4.1", "4.5.2"))).toBe("4.4.1 → 4.5.2");
    expect(changeText(u("3.8", undefined))).toBe("3.8");
    expect(changeText(u(undefined, "2.0"))).toBe("→ 2.0");
  });
  it("puts a word to a probability", () => {
    expect(sureText(0.92)).toBe("Very likely (92%)");
    expect(sureText(0.7)).toBe("Likely (70%)");
    expect(sureText(0.62)).toBe("Not sure (62%)");
  });
});

describe("appLine, activityText and dayLabel", () => {
  const app = (over: Partial<App>, ws?: Partial<App["workspace"]>): App => ({
    repo: { owner: "njts", name: "demo", private: false, fork: false, archived: false, defaultBranch: "main", pushedAt: "", url: "" },
    updates: 0, needsYou: 0, working: false, ...over,
    workspace: ws ? { id: 1, owner: "njts", repo: "demo", createdAt: "", mapState: "mapped", reportOnly: false, watching: true, autoUpdate: false, confirmedAt: "x", ...ws } : undefined,
  });
  it("sums an app up in a few words", () => {
    expect(appLine(app({}))).toBe("Not watched");
    expect(appLine(app({}, { watching: false }))).toBe("Not watched");
    expect(appLine(app({}, { mapState: "mapping" }))).toBe("Reading the repo");
    expect(appLine(app({ updates: 3, needsYou: 1 }, {}))).toBe("3 updates, 1 for you to decide");
    expect(appLine(app({ working: true, updates: 3 }, {}))).toBe("Updating");
    expect(appLine(app({}, {}))).toBe("Up to date");
  });
  it("writes activity in the past tense", () => {
    expect(activityText({ at: "", workspaceId: 1, app: "a", kind: "deployed", subject: "demo on Fly.io" })).toEqual({ text: "Deployed demo on Fly.io", tone: "done" });
    expect(activityText({ at: "", workspaceId: 1, app: "a", kind: "failed", subject: "demo on Fly.io" }).text).toBe("Could not deploy demo on Fly.io");
  });
  it("groups days as people say them", () => {
    const now = new Date(2026, 10, 25, 12);
    expect(dayLabel(new Date(2026, 10, 25, 9).toISOString(), now)).toBe("Today");
    expect(dayLabel(new Date(2026, 10, 24, 23).toISOString(), now)).toBe("Yesterday");
  });
});

describe("groupUpdates", () => {
  const u = (id: number, dep: string, target?: string, over: Partial<Card> = {}): Update => ({
    card: card({ id, dependency: dep, target, ...over }), name: dep.split(":")[1] ?? dep,
  });
  it("makes one row per upgrade, keeping the order", () => {
    const items = groupUpdates([u(1, "npm:@apollo/client", "4.0.0"), u(2, "npm:eslint", "10.0.0"), u(3, "npm:@apollo/client", "4.0.0"), u(4, "runtime:python")]);
    expect(items.map((i) => [i.lead.card.id, i.more.map((m) => m.card.id)])).toEqual([[1, [3]], [2, []], [4, []]]);
  });
  it("shows the change that is being worked on", () => {
    const [it] = groupUpdates([u(1, "npm:x", "2.0"), u(2, "npm:x", "2.0", { work: { id: 1, state: "running", step: "Testing", startedAt: "" } })]);
    expect(itemState(it!)).toMatchObject({ label: "Updating", step: "Testing" });
  });
});

describe("runSteps", () => {
  const w = (over: Partial<Work>): Work => ({ id: 1, state: "running", step: "", startedAt: "", ...over });
  const names = (c: Card, auto = false) => runSteps(c, auto).map((s) => `${s.state}`);
  it("follows a run from drafting to the pull request", () => {
    expect(names(card({ work: w({ step: "Claude is drafting the change" }) }))).toEqual(["running", "waiting", "waiting"]);
    expect(names(card({ work: w({ step: "Running api after the change" }) }))).toEqual(["done", "running", "waiting"]);
    expect(names(card({ work: w({ step: "Opening a draft pull request" }) }))).toEqual(["done", "done", "running"]);
    expect(names(card({ work: w({ state: "failed", step: "Drafting the change", error: "boom" }) }))).toEqual(["failed", "waiting", "waiting"]);
  });
  it("adds the merge and the deploy for an app that updates itself", () => {
    const merged = card({ work: w({ state: "done", step: "Merged after the tests passed.", prState: "merged", prNumber: 6 }) });
    const deploy = { id: 1, workspaceId: 1, kind: "update" as const, state: "done" as const, step: "Live", flyApp: "shop", url: "https://shop.fly.dev", startedAt: "" };
    expect(runSteps(merged, true, deploy).map((s) => s.state)).toEqual(["done", "done", "done", "done", "done"]);
    const opened = runSteps(card({ work: w({ state: "done", prNumber: 5, prUrl: "https://github.com/o/r/pull/5" }) }), false)[2];
    expect(opened).toMatchObject({ detail: "Pull request #5", href: "https://github.com/o/r/pull/5" });
    const held = card({ work: w({ state: "done", step: "Not merged: the tests failed after the change.", prState: "open" }) });
    expect(runSteps(held, true).map((s) => s.state)).toEqual(["done", "done", "done", "held"]);
    expect(names(card({ work: w({ step: "Claude is drafting the change" }) }), true)).toEqual(["running", "waiting", "waiting", "waiting"]);
  });
  it("shows no merge for a draft opened before Auto-update was on", () => {
    const draft = card({ work: w({ state: "done", step: "Opened by omnideltabot[bot].", prState: "open", prNumber: 5 }) });
    expect(runSteps(draft, true).map((s) => s.name)).toEqual(["Draft the change", "Run the tests", "Open a pull request"]);
  });
});
