import type { Board } from "../api/api.gen";

const closed = new Set(["done", "dismissed"]);

/** One plain sentence about the open cards, such as "3 open cards: 1 to act on by a date, 2 security items." */
export function summary(board: Board): string {
  const open = board.columns.filter((c) => !closed.has(c.key)).flatMap((c) => c.cards);
  if (open.length === 0) return "No open cards.";
  const breaking = open.filter((c) => c.verdict === "breaking").length;
  const dated = open.filter((c) => c.verdict === "act_by_date").length;
  const security = open.filter((c) => c.kind === "security" && c.verdict !== "ignore").length;
  const parts = [
    breaking && `${breaking} breaking`,
    dated && `${dated} to act on by a date`,
    security && `${security} security ${security === 1 ? "item" : "items"}`,
  ].filter(Boolean);
  const head = `${open.length} open ${open.length === 1 ? "card" : "cards"}`;
  return parts.length ? `${head}: ${parts.join(", ")}.` : `${head}.`;
}
