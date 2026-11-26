import type { AppUpdates } from "../api/api.gen";
import { boardItems, type BoardItem } from "./board";
import { itemState, type Tone } from "./updates";

/** The upgrades of the user's own apps, open or closed lately, each once. */
function ownItems(groups: AppUpdates[]): BoardItem[] {
  return groups.filter((g) => !g.workspace.reportOnly).flatMap((g) => [...boardItems([g]).values()].flat());
}

/** The updates being drafted, tested or merged right now, the longest-running first. */
export function runningItems(groups: AppUpdates[]): BoardItem[] {
  return ownItems(groups)
    .filter((b) => b.card.work?.state === "running")
    .sort((a, b) => (a.card.work?.startedAt ?? "").localeCompare(b.card.work?.startedAt ?? ""));
}

/**
 * What asks for the user: an update Jev was not sure of, a pull request
 * held for review, or one that failed. An app that does not update itself
 * also asks about every update it has, most urgent first.
 */
export function askingItems(groups: AppUpdates[]): BoardItem[] {
  return ownItems(groups).filter((b) => {
    if (b.card.column === "done" || b.card.column === "dismissed") return false;
    const st = itemState(b.item);
    return st.tone === "failure" || (st.tone === "attention" && (!b.app.workspace.autoUpdate || b.card.column === "needs_you"));
  });
}

/** When an update last moved: its run's end, its run's start, or the card's last change. */
const movedAt = (b: BoardItem) => b.card.work?.finishedAt || b.card.work?.startedAt || b.card.updatedAt;

/** The departure board's rows: the updates that moved most recently, newest first. */
export function departures(groups: AppUpdates[], limit = 8): BoardItem[] {
  return ownItems(groups)
    .sort((a, b) => movedAt(b).localeCompare(movedAt(a)))
    .slice(0, limit);
}

export { movedAt };

/** An update's status on the departure board, in a word or two, and its colour. */
export function departureStatus(b: BoardItem): { word: string; tone: Tone } {
  const w = b.card.work;
  if (w?.state === "running") {
    // The fix service's steps: "Running api before the change", "Opening a draft pull request", …
    const step = w.step.toLowerCase();
    if (step.includes("merg")) return { word: "Merging", tone: "working" };
    if (step.includes("deploy")) return { word: "Deploying", tone: "working" };
    if (step.includes("pull request")) return { word: "Opening PR", tone: "working" };
    if (step.includes("test") || step.includes("before the change") || step.includes("after the change"))
      return { word: "Testing", tone: "working" };
    return { word: "Drafting", tone: "working" };
  }
  if (w?.state === "failed") return { word: "Failed", tone: "failure" };
  switch (b.card.column) {
    case "done":
      return { word: w?.prState === "merged" ? "Merged" : "Done", tone: "done" };
    case "dismissed":
      return { word: "Skipped", tone: "quiet" };
    case "in_review":
      return { word: "In review", tone: "quiet" };
    case "needs_you":
      return { word: "Needs you", tone: "attention" };
    case "do_it":
      return { word: "Starting", tone: "working" };
  }
  return { word: "To do", tone: itemState(b.item).tone === "attention" ? "attention" : "quiet" };
}
