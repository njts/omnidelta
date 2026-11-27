// Triage: the open updates of your own apps, sorted by what they ask of
// you, so a screen can show the few to act on now and fold the rest away.
import type { App, AppUpdates } from "../api/api.gen";
import { boardOrder, type BoardItem } from "./board";
import { appLine, groupUpdates, itemState, type Tone } from "./updates";

/**
 * What an update asks of its owner, in the order to take them: a pull
 * request to look at, an update to start, a failed one to try again, a
 * call to make where the judgment was not sure, an improvement with no
 * rush, and what probably does not matter.
 */
export type Tier = "review" | "update" | "failed" | "unsure" | "later" | "nothing";

export interface TierInfo {
  key: Tier;
  title: string;
  hint: string; // one line under the title
  now: boolean; // worth acting on now: open at first, and counted in the masthead
}

export const tiers: TierInfo[] = [
  { key: "review", title: "Ready to review", hint: "The fix is drafted. Look at the pull request and merge it.", now: true },
  { key: "update", title: "Ready to update", hint: "These touch your code. Update drafts the fix and tests it.", now: true },
  { key: "failed", title: "Did not work", hint: "The update could not be drafted or tested. Try it again.", now: true },
  { key: "unsure", title: "Not sure", hint: "Omnidelta could not tell whether these affect your code.", now: false },
  { key: "later", title: "No rush", hint: "Worth doing when you have time. Nothing breaks without them.", now: false },
  { key: "nothing", title: "Probably nothing", hint: "It thinks these do not affect your code, but was not sure.", now: false },
];

export interface Triage {
  tiers: Record<Tier, BoardItem[]>;
  running: BoardItem[]; // being drafted or tested now
  queued: BoardItem[]; // Omnidelta applies these on its own
  now: number; // how many are worth acting on now
  waiting: number; // how many wait for you in all
}

/** The open upgrades of the user's own apps, each with the change its status comes from. */
export function openItems(groups: AppUpdates[]): BoardItem[] {
  return groups
    .filter((g) => !g.workspace.reportOnly)
    .flatMap((g) => groupUpdates(g.updates).map((item) => ({ item, app: g, card: itemState(item).card })));
}

/**
 * Which tier an open upgrade is in: "running" while it is being worked on,
 * "queued" when Omnidelta will apply it on its own, and otherwise what it
 * asks of you. An app that updates itself asks only about what failed and
 * what it left to you.
 */
export function tierOf(b: BoardItem): Tier | "running" | "queued" {
  const st = itemState(b.item);
  const c = st.card;
  if (c.work?.state === "running") return "running";
  if (st.tone === "failure") return "failed";
  const mine = !b.app.workspace.autoUpdate || c.column === "needs_you";
  if (!mine) return "queued";
  if (st.action === "review") return "review";
  if (c.column === "do_it") return "queued"; // started, not yet picked up
  if (c.verdict === "ignore") return "nothing";
  if (c.column === "needs_you") return "unsure";
  return st.tone === "attention" ? "update" : "later";
}

/** Sorts the open upgrades of the user's own apps into tiers, the most urgent first in each. */
export function triage(groups: AppUpdates[]): Triage {
  const out: Triage = {
    tiers: { review: [], update: [], failed: [], unsure: [], later: [], nothing: [] },
    running: [],
    queued: [],
    now: 0,
    waiting: 0,
  };
  for (const b of openItems(groups)) {
    const t = tierOf(b);
    if (t === "running") out.running.push(b);
    else if (t === "queued") out.queued.push(b);
    else out.tiers[t].push(b);
  }
  // A pull request whose tests passed comes before one whose tests failed or did not run.
  const tested = (b: BoardItem) => (b.card.work?.testsPassed === true ? 0 : b.card.work?.testsPassed === false ? 2 : 1);
  out.tiers.review.sort((a, b) => tested(a) - tested(b) || boardOrder(a.card, b.card));
  for (const k of ["update", "failed", "unsure", "later", "nothing"] as const) out.tiers[k].sort((a, b) => boardOrder(a.card, b.card));
  for (const t of tiers) {
    out.waiting += out.tiers[t.key].length;
    if (t.now) out.now += out.tiers[t.key].length;
  }
  return out;
}

/** Every upgrade that waits for you, the ones to act on now first. */
export function waitingItems(t: Triage): BoardItem[] {
  return tiers.flatMap((x) => t.tiers[x.key]);
}

/** What a row's chip says for its tier, and its colour: how the tests went, the verdict, or how sure. */
export function tierChip(b: BoardItem, tier: Tier, percent: (p: number) => string): { tone: Tone; label: string } {
  const st = itemState(b.item);
  const w = st.card.work;
  switch (tier) {
    case "review":
      if (w?.testsPassed === true) return { tone: "done", label: "Tests passed" };
      if (w?.testsPassed === false) return { tone: "failure", label: "Tests failed" };
      return { tone: "quiet", label: "No tests ran" };
    case "unsure":
      return { tone: "attention", label: st.card.confidence ? `Not sure, ${percent(st.card.confidence)}` : "Not sure" };
    case "nothing":
      return { tone: "quiet", label: st.card.confidence ? `Ignore, ${percent(st.card.confidence)}` : "Ignore" };
    default:
      return { tone: st.tone, label: st.label };
  }
}

/**
 * A watched app in a line: what to do now and what can wait, as the
 * Updates page counts them; or how it stands when it has nothing open, is
 * being read, or is someone else's.
 */
export function appSummary(a: App, g: AppUpdates | undefined): string {
  if (!g || a.working || a.workspace?.reportOnly) return appLine(a);
  const t = triage([g]);
  if (t.waiting === 0) return appLine(a);
  const wait = t.waiting - t.now;
  if (t.now === 0) return `Nothing to do now, ${wait} can wait`;
  return wait > 0 ? `${t.now} to do now, ${wait} can wait` : `${t.now} to do now`;
}
