import type { App, Update } from "../api/api.gen";
import type { Activity, Card, Deploy } from "../api/model.gen";
import { dueText, percent, shortDay } from "./format";

/**
 * What a status means, which decides its colour: attention (orange) for
 * what asks for action, failure (red) for what went wrong, done (green)
 * for what worked, working for what is under way, quiet (grey) for the
 * rest. The word always says it too; colour is never the only signal.
 */
export type Tone = "attention" | "failure" | "done" | "working" | "quiet";

/** The one thing a row offers. */
export type RowAction = "update" | "review" | "retry" | "none";

export interface RowState {
  tone: Tone;
  label: string;
  action: RowAction;
  step?: string; // what a running update is doing
}

const kindWords: Record<string, string> = {
  api_change: "API change",
  deprecation: "Deprecated",
  end_of_life: "End of life",
  security: "Security fix",
  pricing: "Pricing change",
  feature: "New feature",
};

/** What a row shows of an update: its status, in a word or two, and its action. */
export function rowState(card: Card, now: Date = new Date()): RowState {
  const w = card.work;
  if (card.column === "done") return { tone: "done", label: w?.prState === "merged" ? "Merged" : "Done", action: "none" };
  if (card.column === "dismissed") return { tone: "quiet", label: "Skipped", action: "none" };
  if (w?.state === "running") return { tone: "working", label: "Updating", action: "none", step: w.step };
  if (w?.state === "failed") return { tone: "failure", label: "Update failed", action: "retry" };
  if (w?.state === "done" && w.prUrl && w.prState !== "merged" && w.prState !== "closed") {
    if (card.column === "needs_you") return { tone: "attention", label: "Needs your review", action: "review" };
    return { tone: "quiet", label: "Pull request open", action: "review" };
  }
  if (w?.prState === "closed") return { tone: "quiet", label: "Pull request closed", action: "update" };
  if (card.column === "do_it" && !w) return { tone: "quiet", label: "Not started", action: "update" };
  if (card.column === "needs_you") return { tone: "attention", label: "Not sure", action: "update" };
  if (card.kind === "security" && card.findings?.length) {
    const n = card.findings.filter((f) => f.reach === "reachable").length;
    return n > 0
      ? { tone: "attention", label: n === 1 ? "1 vulnerability in use" : `${n} vulnerabilities in use`, action: "update" }
      : { tone: "quiet", label: "Vulnerable version", action: "update" };
  }
  if (card.verdict === "breaking") return { tone: "attention", label: "Breaking change", action: "update" };
  if (card.verdict === "act_by_date") {
    const due = card.deadline ? dueText(card.deadline, now) : "Act soon";
    return { tone: "attention", label: due.charAt(0).toUpperCase() + due.slice(1), action: "update" };
  }
  return { tone: "quiet", label: kindWords[card.kind] ?? "Update", action: "update" };
}

/**
 * A card's title without the dependency's name in front ("stripe: Removed
 * the shims" → "Removed the shims"), since the row shows the name already.
 */
export function shortTitle(title: string, name: string): string {
  const n = name.toLowerCase();
  // "stripe: …", "openai 1.0.0: …", or a word of the name, as "runner: …" for GitHub-hosted runner.
  const m = title.match(/^(\S+)(?: [^\s:]+)?: (.+)$/);
  if (!n || !m) return title;
  const head = (m[1] ?? "").toLowerCase();
  if (head !== n && !n.split(/[\s/]+/).includes(head)) return title;
  const out = (m[2] ?? "").trim();
  return out ? out.charAt(0).toUpperCase() + out.slice(1) : title;
}

// A commit a version is pinned to, such as an action's: its first seven characters say enough.
const short = (v: string) => (/^[0-9a-f]{40}$/.test(v) ? v.slice(0, 7) : v);

/** The version change a row shows: "0.28.1 → 1.0.0", or the version in use alone. */
export function changeText(u: Update): string {
  const from = short(u.current?.replace(/^v/, "") ?? "");
  const to = short(u.card.target?.replace(/^v/, "") ?? "");
  if (from && to && from !== to) return `${from} → ${to}`;
  if (to) return `→ ${to}`;
  return from;
}

/** How sure a judgment is, as a word with its number: people cannot tell whether a bare 80% is high. */
export function sureText(p: number): string {
  const word = p >= 0.85 ? "Very likely" : p >= 0.67 ? "Likely" : "Not sure";
  return `${word} (${percent(p)})`;
}

/** What an app's deploy line says. */
export function deployState(d: Deploy | undefined): { tone: Tone; label: string } | undefined {
  if (!d) return undefined;
  switch (d.state) {
    case "running":
      return { tone: "working", label: d.step || "Deploying" };
    case "failed":
      return { tone: "failure", label: "Deploy failed" };
  }
  return { tone: "done", label: "Live" };
}

/** What an app's row says about it in a few words. */
export function appLine(a: App): string {
  const ws = a.workspace;
  if (!ws?.watching) return "Not watched";
  if (ws.mapState === "mapping" || ws.mapState === "none") return "Reading the repo";
  if (ws.mapState === "failed") return "Could not read the repo";
  if (!ws.confirmedAt) return "Reading the repo";
  if (a.working) return "Updating";
  if (a.updates === 0) return "Up to date";
  const n = a.updates === 1 ? "1 update" : `${a.updates} updates`;
  return a.needsYou > 0 ? `${n}, ${a.needsYou} for you to decide` : n;
}

const verbs: Record<Activity["kind"], { word: string; tone: Tone }> = {
  found: { word: "Found", tone: "quiet" },
  drafted: { word: "Opened a pull request for", tone: "quiet" },
  merged: { word: "Merged", tone: "done" },
  deployed: { word: "Deployed", tone: "done" },
  failed: { word: "Could not update", tone: "failure" },
};

/** One activity entry as a past-tense sentence and a tone. */
export function activityText(a: Activity): { text: string; tone: Tone } {
  const v = verbs[a.kind];
  if (a.kind === "failed" && a.subject.endsWith(" on Fly.io")) {
    return { text: `Could not deploy ${a.subject}`, tone: v.tone };
  }
  return { text: `${v.word} ${a.subject}`, tone: v.tone };
}

// A pull request named at the start of an activity's detail: "Pull request #11. web passed …".
const prAtStart = /^Pull request #(\d+)\.\s*/;

/** Where an activity entry links to, and what the link says: the pull request by its number, when it names one. */
export function activityLink(a: Activity): { url: string; label: string } | undefined {
  if (!a.url) return undefined;
  const m = a.detail?.match(prAtStart);
  return { url: a.url, label: m ? `Pull request #${m[1]}` : "Open" };
}

/** A refusal GitHub sent as it was, "github: HTTP 422: {…}", in words. Older runs stored them raw. */
export function githubInWords(text: string): string {
  const m = text.match(/^github(?: [^:]*)?: HTTP (\d{3}):\s*([\s\S]*)$/);
  if (!m) return text;
  const status = Number(m[1]);
  let message = "";
  try {
    const body: unknown = JSON.parse(m[2] ?? "");
    if (typeof body === "object" && body !== null && typeof (body as { message?: unknown }).message === "string") {
      message = (body as { message: string }).message.trim().replace(/\.$/, "");
    }
  } catch {
    // not JSON: the status alone
  }
  if (status >= 500) return `GitHub had a problem on its side (HTTP ${status}). Try again in a few minutes.`;
  if (status === 403) return "GitHub refused the change: Omnidelta's GitHub App may not change these files. If they are CI workflow files, grant it the Workflows permission.";
  // An empty commit: every file the change touched was a workflow file, left out for want of the permission.
  if (status === 422 && message === "Invalid tree info") {
    return "The change was only to CI workflow files, which Omnidelta's GitHub App may change only with the Workflows permission.";
  }
  return message ? `GitHub refused the change: ${message} (HTTP ${status}).` : `GitHub refused the change (HTTP ${status}).`;
}

/** A worker that could not be made, as older runs stored it: "create worker od-fix-31-…: …". */
const workerFailed = /^create worker \S+: /;

/** An activity's detail as the timeline shows it: the pull request goes to the link, test results say so, and refusals are in words. */
// How the tests went, as runs once wrote it: "api passed before the change and passed after".
const oldTests = /^(\S+) (passed|failed|timed out|was not run) before the change and (passed|failed|timed out) after$/;

/** A run's test summary in the words runs use now: "The api tests passed before the change and passed after it." */
export function testsText(s: string): string {
  const parts = s.replace(/\.$/, "").split("; ");
  if (!s || !parts.every((p) => oldTests.test(p))) return s;
  const text =
    parts
      .map((p) =>
        p.replace(oldTests, (_m, job: string, before: string, after: string) =>
          `the ${job} tests ${before === "was not run" ? "were not run" : before} before the change and ${after} after it`,
        ),
      )
      .join("; ") + ".";
  return text.charAt(0).toUpperCase() + text.slice(1);
}

/**
 * How a pull request's tests went, in two words for a tag: from the
 * sentence a run wrote. Nothing for any other entry.
 */
export function activityChip(a: Activity): { tone: Tone; label: string } | undefined {
  if (a.kind !== "drafted") return undefined;
  const d = (a.detail ?? "").replace(prAtStart, "").trim().toLowerCase();
  if (!d) return undefined;
  if (d.includes("could not run")) return { tone: "attention", label: "Tests did not run" };
  if (d.startsWith("no tests")) return { tone: "quiet", label: "No tests ran" };
  if (/(failed|timed out) after/.test(d)) return { tone: "failure", label: "Tests failed" };
  if (d.includes("passed after")) return { tone: "done", label: "Tests passed" };
  return undefined;
}

export function activityDetail(a: Activity): string {
  const d = (a.detail ?? "").replace(prAtStart, "").trim();
  if (!d) return "";
  if (a.kind === "failed" && workerFailed.test(d)) {
    return "Omnidelta could not start a worker: the Sprites API did not answer in time. Try again.";
  }
  if (a.kind === "failed") return githubInWords(d);
  if (a.kind === "drafted") return testsText(d);
  return d;
}

/** What the Updates page counts on its flaps, over the user's own apps. */
export interface UpdatesSummary {
  open: number; // upgrades not done or skipped
  updating: number; // being drafted or tested now
  mergedWeek: number; // merged in the last seven days
}

export function updatesSummary(
  apps: { workspace: { reportOnly: boolean; autoUpdate: boolean }; updates: Update[] }[],
  activity: Activity[],
  now: Date = new Date(),
): UpdatesSummary {
  const mine = apps.filter((g) => !g.workspace.reportOnly);
  const items = mine.flatMap((g) => groupUpdates(g.updates));
  const states = items.map((it) => itemState(it, now).card.work);
  const week = now.getTime() - 7 * 24 * 3600 * 1000;
  return {
    open: items.length,
    updating: states.filter((w) => w?.state === "running").length,
    mergedWeek: activity.filter((a) => a.kind === "merged" && new Date(a.at).getTime() >= week).length,
  };
}

/** "Today", "Yesterday", or the date, for grouping a timeline by day. */
export function dayLabel(iso: string, now: Date = new Date()): string {
  const d = new Date(iso);
  const day = (x: Date) => `${x.getFullYear()}-${x.getMonth()}-${x.getDate()}`;
  if (day(d) === day(now)) return "Today";
  const y = new Date(now);
  y.setDate(now.getDate() - 1);
  if (day(d) === day(y)) return "Yesterday";
  return shortDay(d, now);
}

/** One upgrade of a dependency: its open changes (see upgradeOf), the most urgent first. */
export interface UpdateItem {
  key: string;
  lead: Update;
  more: Update[];
}

/**
 * The upgrade a change is part of, as the server names it (Card.Upgrade):
 * the changes of a dependency that arrive in the same version or, where no
 * version is known, that got the same verdict, as when several sources
 * report one change. Empty for a change of no known dependency.
 */
export function upgradeOf(c: Card): string {
  if (!c.dependency) return "";
  return c.target ? `${c.dependency}|${c.target}` : `${c.dependency}||${c.verdict}`;
}

// Whether a run is working on the change or has a pull request for it.
const busy = (c: Card) => !!c.work && (c.work.state === "running" || !!c.work.prUrl);

/**
 * Groups updates into upgrades, one row each, in the order given: the rows
 * the server counts (rowKeys in internal/store/apps.go). Where no version
 * is known, a change with a run of its own has its own row, and the others
 * of its upgrade join the first such run that is under way or has a pull
 * request; without one, they share a row of their own.
 */
export function groupUpdates(list: Update[]): UpdateItem[] {
  const runs = new Map<string, string>();
  for (const u of list) {
    const up = upgradeOf(u.card);
    if (up && !u.card.target && busy(u.card) && !runs.has(up)) runs.set(up, `card|${u.card.id}`);
  }
  const byKey = new Map<string, UpdateItem>();
  for (const u of list) {
    const c = u.card;
    const up = upgradeOf(c);
    const key = !up || (!c.target && c.work) ? `card|${c.id}` : (!c.target && runs.get(up)) || up;
    const it = byKey.get(key);
    if (it) it.more.push(u);
    else byKey.set(key, { key, lead: u, more: [] });
  }
  return [...byKey.values()];
}

/** An upgrade's status: the first of its changes that is being worked on, or the most urgent. */
export function itemState(it: UpdateItem, now: Date = new Date()): RowState & { card: Card } {
  const all = [it.lead, ...it.more];
  const working = all.find((u) => u.card.work && (u.card.work.state === "running" || u.card.work.prUrl));
  const pick = working ?? it.lead;
  return { ...rowState(pick.card, now), card: pick.card };
}

export type StepState = "done" | "running" | "failed" | "held" | "waiting";

export interface RunStep {
  name: string;
  state: StepState;
  detail?: string;
  href?: string; // where the detail links to, such as the pull request
}

/** Which stage a run's step text belongs to: drafting, testing or the pull request. */
function stageOf(step: string): number {
  const s = step.toLowerCase();
  if (s.includes("pull request")) return 2;
  if (s.includes("test worker") || s.includes("before the change") || s.includes("after the change") || s.includes("tests")) return 1;
  return 0;
}

/**
 * What an update has done and is doing, as steps: draft, test, pull
 * request, and for an app that updates itself, merge and deploy.
 */
export function runSteps(card: Card, auto: boolean, deploy?: Deploy): RunStep[] {
  const w = card.work;
  if (!w) return [];
  // A run that finished as a draft for review, such as one from before
  // Auto-update was on, has nothing to merge.
  const merged = w.prState === "merged" || w.step.startsWith("Merged");
  // A merged run shows its merge even once Auto-update is off again.
  const merges = merged || (auto && (w.state !== "done" || w.step.startsWith("Not merged")));
  const steps: RunStep[] = [
    { name: "Draft the change", state: "waiting" },
    { name: "Run the tests", state: "waiting" },
    { name: "Open a pull request", state: "waiting" },
  ];
  if (merges) steps.push({ name: "Merge when the tests pass", state: "waiting" });
  if (merges && deploy !== undefined) steps.push({ name: "Deploy to Fly.io", state: "waiting" });
  const at = stageOf(w.step);
  const upTo = (n: number) => steps.slice(0, n).forEach((s) => (s.state = "done"));
  if (w.state === "running") {
    upTo(at);
    steps[at] = { ...steps[at]!, state: "running", detail: w.step };
    return steps;
  }
  if (w.state === "failed") {
    upTo(at);
    steps[at] = { ...steps[at]!, state: "failed", detail: w.error };
    return steps;
  }
  upTo(3);
  steps[0] = { ...steps[0]!, detail: "By Claude Code, on a worker Sprite." };
  steps[1] = { ...steps[1]!, detail: w.tests ? `On a worker Sprite. ${testsText(w.tests)}` : undefined };
  steps[2] = { ...steps[2]!, detail: w.prNumber ? `Pull request #${w.prNumber}` : undefined, href: w.prUrl || undefined };
  if (!merges) return steps;
  if (merged) {
    steps[3] = { ...steps[3]!, state: "done", detail: w.step.startsWith("Merged") ? w.step : "Merged." };
    if (steps[4] && deploy) {
      const s: StepState = deploy.state === "running" ? "running" : deploy.state === "failed" ? "failed" : "done";
      steps[4] = { ...steps[4], state: s, detail: deploy.state === "failed" ? deploy.error : deploy.state === "running" ? deploy.step : deploy.url };
    }
  } else {
    steps[3] = { ...steps[3]!, state: "held", detail: w.step };
  }
  return steps;
}
