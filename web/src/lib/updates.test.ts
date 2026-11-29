import { describe, expect, it } from "vitest";
import type { App, Update } from "../api/api.gen";
import type { Activity, Card, Work } from "../api/model.gen";
import { activityChip, activityDetail, activityLink, activityText, appLine, changeText, dayLabel, githubInWords, groupUpdates, itemState, rowState, runSteps, shortTitle, sureText, testsText, updatesSummary } from "./updates";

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
    expect(dayLabel(new Date(2026, 10, 3, 9).toISOString(), now)).toBe("3 Nov");
    expect(dayLabel(new Date(2025, 8, 30, 9).toISOString(), now)).toBe("30 Sep 2025");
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
  it("makes one row of the changes with no version that got the same verdict, as the server counts them", () => {
    const rows = (list: Update[]) => groupUpdates(list).map((i) => [i.lead.card.id, ...i.more.map((m) => m.card.id)]);
    const runner = (id: number, over: Partial<Card> = {}) => u(id, "github-actions:runner", undefined, { verdict: "act_by_date", ...over });
    // Three sources report the runner's label change; another verdict is another row.
    expect(rows([runner(1), runner(2), runner(3, { verdict: "ignore" }), runner(4)])).toEqual([[1, 2, 4], [3]]);
    // A pull request for the change gathers the rest, wherever it is in the list.
    const pr = work({ prUrl: "https://github.com/o/r/pull/15", prNumber: 15 });
    const [it] = groupUpdates([runner(1), runner(2, { work: pr })]);
    expect(it?.more.map((m) => m.card.id)).toEqual([2]);
    expect(itemState(it!).card.id).toBe(2);
    // Two runs of their own stay two rows, so neither pull request is hidden.
    expect(rows([runner(1, { work: pr }), runner(2, { work: pr }), runner(3)])).toEqual([[1, 3], [2]]);
    // A run that failed keeps its row; the others wait in theirs.
    expect(rows([runner(1, { work: work({ state: "failed" }) }), runner(2)])).toEqual([[1], [2]]);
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
  it("keeps the merge of a run merged before Auto-update was turned off", () => {
    const merged = card({ work: w({ state: "done", step: "Merged after the tests passed.", prState: "merged", prNumber: 9 }) });
    expect(runSteps(merged, false).map((s) => `${s.name}:${s.state}`)).toEqual([
      "Draft the change:done",
      "Run the tests:done",
      "Open a pull request:done",
      "Merge when the tests pass:done",
    ]);
  });
  it("says where the change was drafted and tested", () => {
    const done = card({ work: w({ state: "done", tests: "web passed before the change and passed after.", prNumber: 4 }) });
    const [draft, tests] = runSteps(done, false);
    expect(draft?.detail).toBe("By Claude Code, on a worker Sprite.");
    expect(tests?.detail).toBe("On a worker Sprite. The web tests passed before the change and passed after it.");
  });
  it("shows no merge for a draft opened before Auto-update was on", () => {
    const draft = card({ work: w({ state: "done", step: "Opened by omnideltabot[bot].", prState: "open", prNumber: 5 }) });
    expect(runSteps(draft, true).map((s) => s.name)).toEqual(["Draft the change", "Run the tests", "Open a pull request"]);
  });
});

describe("shortTitle", () => {
  it("drops the dependency's name the row already shows", () => {
    expect(shortTitle("stripe: removed the stripe.error module", "stripe")).toBe("Removed the stripe.error module");
    expect(shortTitle("openai 1.0.0: the client is a class now", "openai")).toBe("The client is a class now");
    expect(shortTitle("@types/react-icons: IconType changed", "@types/react-icons")).toBe("IconType changed");
    expect(shortTitle("runner: the ubuntu-latest label moves", "GitHub-hosted runner")).toBe("The ubuntu-latest label moves");
  });
  it("keeps a title that only starts with the name in a sentence", () => {
    expect(shortTitle("Python 3.8 reached its end of life on 2024-10-07", "python")).toBe("Python 3.8 reached its end of life on 2024-10-07");
    expect(shortTitle("stripe-mock moved", "stripe")).toBe("stripe-mock moved");
  });
});

describe("rowState on the board", () => {
  it("names done, merged, skipped and unstarted updates, with nothing to press", () => {
    expect(rowState(card({ column: "done", work: work({ prState: "merged" }) })).label).toBe("Merged");
    expect(rowState(card({ column: "done" })).label).toBe("Done");
    expect(rowState(card({ column: "dismissed" }))).toEqual({ tone: "quiet", label: "Skipped", action: "none" });
    expect(rowState(card({ column: "do_it" }))).toEqual({ tone: "quiet", label: "Not started", action: "update" });
  });
});

describe("activity in words", () => {
  const act = (over: Partial<Activity>): Activity => ({ at: "", workspaceId: 1, app: "acme/shop", kind: "drafted", subject: "axios 1.0.0", ...over });
  it("links a pull request by its number and labels the test results", () => {
    const a = act({ url: "https://github.com/acme/shop/pull/10", detail: "Pull request #10. web passed before the change and failed after." });
    expect(activityLink(a)).toEqual({ url: "https://github.com/acme/shop/pull/10", label: "Pull request #10" });
    expect(activityDetail(a)).toBe("The web tests passed before the change and failed after it.");
    expect(activityDetail(act({ kind: "merged", detail: "Pull request #9." }))).toBe("");
  });
  it("puts GitHub's raw refusals in words", () => {
    expect(githubInWords('github: HTTP 422: {"message":"Reference already exists","status":"422"}')).toBe("GitHub refused the change: Reference already exists (HTTP 422).");
    expect(githubInWords('github: HTTP 422: {"message":"Invalid tree info","status":"422"}')).toMatch(/^The change was only to CI workflow files/);
    expect(githubInWords("github: HTTP 500: ")).toBe("GitHub had a problem on its side (HTTP 500). Try again in a few minutes.");
    expect(githubInWords("The service restarted during the run.")).toBe("The service restarted during the run.");
    const worker = act({ kind: "failed", detail: 'create worker od-fix-31-78a5d1: failed to create sprite: Post "https://api.sprites.dev/v1/sprites": net/http: TLS handshake timeout' });
    expect(activityDetail(worker)).toMatch(/^Omnidelta could not start a worker/);
  });
});

describe("updatesSummary", () => {
  it("counts the user's own apps: open, running and merged this week", () => {
    const now = new Date("2026-11-26T12:00:00Z");
    const u = (c: Card): Update => ({ card: c, name: "x" });
    const mine = {
      workspace: { reportOnly: false, autoUpdate: false },
      updates: [
        u(card({ id: 1, dependency: "npm:a", target: "1" })),
        u(card({ id: 2, dependency: "npm:b", target: "1", work: work({ state: "running" }) })),
        u(card({ id: 3, dependency: "npm:c", target: "1", column: "in_review", work: work({ prUrl: "u", prState: "open" }) })),
      ],
    };
    const theirs = { workspace: { reportOnly: true, autoUpdate: false }, updates: [u(card({ id: 9, column: "needs_you" }))] };
    const act = (at: string): Activity => ({ at, workspaceId: 1, app: "acme/shop", kind: "merged", subject: "a 1" });
    expect(updatesSummary([mine, theirs], [act("2026-11-25T00:00:00Z"), act("2026-11-01T00:00:00Z")], now)).toEqual({
      open: 3,
      updating: 1,
      mergedWeek: 1,
    });
  });
});

describe("monogramOf", () => {
  it("takes the first letters of the first two words, or the first two letters", async () => {
    const { monogramOf } = await import("../components/Monogram");
    expect(monogramOf("omnidelta-demo")).toBe("OD");
    expect(monogramOf("console")).toBe("CO");
    expect(monogramOf("www.unifraction.io")).toBe("WU");
    expect(monogramOf("x")).toBe("X");
  });
});

describe("testsText", () => {
  it("names each job's tests, as runs write it now", () => {
    expect(testsText("api passed before the change and failed after.")).toBe("The api tests passed before the change and failed after it.");
    expect(testsText("web was not run before the change and passed after; api passed before the change and timed out after.")).toBe(
      "The web tests were not run before the change and passed after it; the api tests passed before the change and timed out after it.",
    );
  });
  it("leaves any other summary as it is", () => {
    expect(testsText("No tests cover the changed files.")).toBe("No tests cover the changed files.");
    expect(testsText("The api tests passed before the change and passed after it.")).toBe("The api tests passed before the change and passed after it.");
    expect(testsText("")).toBe("");
  });
});

describe("activityChip", () => {
  const drafted = (detail: string) => ({ at: "", workspaceId: 1, app: "a/b", kind: "drafted" as const, subject: "x", detail });
  it("says how a pull request's tests went in two words", () => {
    expect(activityChip(drafted("Pull request #19. The worker tests passed before the change and passed after it."))).toEqual({ tone: "done", label: "Tests passed" });
    expect(activityChip(drafted("Pull request #18. The worker tests passed before the change and failed after it."))).toEqual({ tone: "failure", label: "Tests failed" });
    expect(activityChip(drafted("Pull request #9. web passed before the change and timed out after; api passed before the change and passed after."))?.label).toBe("Tests failed");
    expect(activityChip(drafted("Pull request #17. No tests cover the changed files."))).toEqual({ tone: "quiet", label: "No tests ran" });
    expect(activityChip(drafted("Pull request #20. The tests could not run: the Sprites API did not answer in time."))?.label).toBe("Tests did not run");
  });
  it("has nothing to say about other entries", () => {
    expect(activityChip({ at: "", workspaceId: 1, app: "a/b", kind: "merged", subject: "x", detail: "Pull request #9." })).toBeUndefined();
    expect(activityChip(drafted(""))).toBeUndefined();
  });
});
