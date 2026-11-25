import { useRef, useState } from "react";
import { useSearchParams } from "react-router";
import type { AppUpdates, Update } from "../../api/api.gen";
import type { Column } from "../../api/model.gen";
import { useCardAction, type CardAction } from "../../api/queries";
import { appItems, columnLabel } from "../../lib/board";
import type { UpdateItem } from "../../lib/updates";
import type { ToastMessage } from "../Toast";

// "{name} {past participle}": what the user's action did.
const doneWords: Record<CardAction, string> = {
  update: "update started",
  retry: "update started again",
  skip: "skipped",
  restore: "brought back",
  done: "marked as done",
  move: "moved",
};

// Below this, Jev's verdict waits for a person, so a skipped update brought back waits too.
const sure = 0.67;

/**
 * Opens an update's details from the address, and acts on updates with a
 * word of what happened. Skipping, marking done and moving offer Undo,
 * which puts the update back in the column it came from.
 */
export function useUpdateActions() {
  const [params, setParams] = useSearchParams();
  const act = useCardAction();
  const [toast, setToast] = useState<ToastMessage | null>(null);
  const toastId = useRef(0);
  const openId = Number(params.get("update")) || 0;
  const open = (cardId: number) =>
    setParams((p) => {
      p.set("update", String(cardId));
      return p;
    });
  const close = () =>
    setParams((p) => {
      p.delete("update");
      return p;
    });
  const say = (t: Omit<ToastMessage, "id">) => setToast({ ...t, id: ++toastId.current });

  const run = (u: Update, action: CardAction, column?: Column, undoing = false) => {
    const from = u.card.column;
    const to = column ?? (action === "restore" ? (u.card.confidence < sure ? "needs_you" : "new") : undefined);
    act.mutate(
      { cardId: u.card.id, action, column: to },
      {
        onSuccess: () => {
          if (undoing) {
            say({ text: `${u.name} put back in ${columnLabel(to ?? from)}`, tone: "info" });
            return;
          }
          const text = action === "move" && to ? `${u.name} moved to ${columnLabel(to)}` : `${u.name} ${doneWords[action]}`;
          const undo = action === "skip" || action === "done" || action === "move";
          say({
            text,
            tone: "info",
            action: undo
              ? { label: "Undo", run: () => run({ ...u, card: { ...u.card, column: to ?? from } }, "move", from, true) }
              : undefined,
          });
        },
        onError: (err) => say({ text: `Could not change ${u.name}: ${err.message}`, tone: "error" }),
      },
    );
  };
  return { openId, open, close, run, busyCard: act.isPending ? act.variables?.cardId : undefined, toast };
}

/** The upgrade that holds a card, and its app, for the sheet the address opens. */
export function findItem(
  groups: AppUpdates[],
  cardId: number,
): { item: UpdateItem; g: AppUpdates; updates: Map<number, Update> } | undefined {
  if (!cardId) return undefined;
  for (const g of groups) {
    for (const item of appItems(g)) {
      if ([item.lead, ...item.more].some((x) => x.card.id === cardId)) {
        return { item, g, updates: new Map([...g.updates, ...(g.closed ?? [])].map((u) => [u.card.id, u])) };
      }
    }
  }
  return undefined;
}
