import type { AppUpdates, Updates } from "../api/api.gen";
import type { Card, Column, Verdict, Work } from "../api/model.gen";
import { groupUpdates, itemState, type UpdateItem } from "./updates";

const verdictRank: Record<Verdict, number> = { breaking: 0, act_by_date: 1, worth_implementing: 2, ignore: 3 };

/** Board order, the same as the server's: most urgent verdict, then nearest deadline, then oldest. */
export function boardOrder(a: Card, b: Card): number {
  const v = verdictRank[a.verdict] - verdictRank[b.verdict];
  if (v !== 0) return v;
  if (a.deadline && b.deadline && a.deadline !== b.deadline) return a.deadline < b.deadline ? -1 : 1;
  if (a.deadline && !b.deadline) return -1;
  if (!a.deadline && b.deadline) return 1;
  return a.id - b.id;
}

export interface BoardColumn {
  key: Column;
  label: string;
  hint: string; // shown while the column is empty
  closed: boolean; // Done and Skipped: the newest first, and narrower
}

/** The columns, left to right: the life of an update. The labels are the server's. */
export const boardColumns: BoardColumn[] = [
  { key: "new", label: "To do", hint: "Updates to apply.", closed: false },
  { key: "needs_you", label: "Needs you", hint: "Not sure, or a pull request to review.", closed: false },
  { key: "do_it", label: "Updating", hint: "Drop an update here to start it.", closed: false },
  { key: "in_review", label: "In review", hint: "Pull requests to merge.", closed: false },
  { key: "done", label: "Done", hint: "Merged or done lately.", closed: true },
  { key: "dismissed", label: "Skipped", hint: "Skipped lately.", closed: true },
];

export const columnLabel = (key: Column): string => boardColumns.find((c) => c.key === key)?.label ?? key;

/** One upgrade on the board: its changes, its app, and the change its column and status come from. */
export interface BoardItem {
  item: UpdateItem;
  app: AppUpdates;
  card: Card;
}

/** An app's upgrades: the open ones, then the done and the skipped, each grouped on its own. */
export function appItems(g: AppUpdates): UpdateItem[] {
  const closed = g.closed ?? [];
  return [
    ...groupUpdates(g.updates),
    ...groupUpdates(closed.filter((u) => u.card.column === "done")),
    ...groupUpdates(closed.filter((u) => u.card.column === "dismissed")),
  ];
}

/**
 * Places every upgrade once, in the column of the change its status comes
 * from: the one being worked on, or the most urgent. Open columns put the
 * most urgent first; Done and Skipped the newest.
 */
export function boardItems(groups: AppUpdates[]): Map<Column, BoardItem[]> {
  const out = new Map<Column, BoardItem[]>(boardColumns.map((c) => [c.key, []]));
  for (const g of groups) {
    for (const item of appItems(g)) {
      const card = itemState(item).card;
      out.get(card.column)?.push({ item, app: g, card });
    }
  }
  // The user's own apps first, as in the list; repos watched in report-only mode after them.
  const theirs = (b: BoardItem) => (b.app.workspace.reportOnly ? 1 : 0);
  for (const col of boardColumns) {
    const list = out.get(col.key) ?? [];
    if (col.closed) list.sort((a, b) => b.card.updatedAt.localeCompare(a.card.updatedAt) || b.card.id - a.card.id);
    else list.sort((a, b) => theirs(a) - theirs(b) || boardOrder(a.card, b.card));
  }
  return out;
}

/** What dropping an upgrade in a column does. */
export type Drop = "update" | "skip" | "done" | "move";

/**
 * Where a person may drop an upgrade, and what each drop does. A running
 * update and a merged one stay where they are: Omnidelta moves them. An
 * open pull request can only be marked done or skipped. Updating starts
 * the fix, so it takes only repos Omnidelta may write to.
 */
export function dropsFor(b: BoardItem): Map<Column, Drop> {
  const drops = new Map<Column, Drop>();
  const w = b.card.work;
  if (w?.state === "running" || w?.prState === "merged") return drops;
  const prOpen = Boolean(w?.prUrl) && w?.prState !== "closed";
  drops.set("done", "done");
  drops.set("dismissed", "skip");
  if (!prOpen) {
    drops.set("new", "move");
    drops.set("needs_you", "move");
    if (!b.app.workspace.reportOnly) drops.set("do_it", "update");
  }
  drops.delete(b.card.column);
  return drops;
}

const running = (): Work => ({ id: 0, state: "running", step: "Starting", startedAt: new Date().toISOString() });

/**
 * The updates with a card moved, as the server will have them: the other
 * changes of its upgrade move with it, except into Updating, where the
 * fix gathers them itself. Used to show a move before the server answers.
 */
export function moveInUpdates(data: Updates, cardId: number, to: Column): Updates {
  const all = data.apps.flatMap((g) => [...g.updates, ...(g.closed ?? [])]);
  const card = all.find((u) => u.card.id === cardId)?.card;
  if (!card || card.column === to) return data;
  const open = (c: Column) => c !== "done" && c !== "dismissed";
  const together = (c: Card) =>
    c.id === cardId ||
    (to !== "do_it" &&
      c.workspaceId === card.workspaceId &&
      Boolean(card.dependency && card.target) &&
      c.dependency === card.dependency &&
      c.target === card.target &&
      !c.work &&
      (open(card.column) ? open(c.column) : c.column === card.column));
  const move = (c: Card): Card => {
    if (!together(c)) return c;
    const moved = { ...c, column: to, updatedAt: new Date().toISOString() };
    if (c.id === cardId && to === "do_it" && (!c.work || c.work.state === "failed")) moved.work = running();
    return moved;
  };
  return {
    ...data,
    apps: data.apps.map((g) => ({
      ...g,
      updates: g.updates.map((u) => ({ ...u, card: move(u.card) })),
      closed: g.closed?.map((u) => ({ ...u, card: move(u.card) })),
    })),
  };
}
