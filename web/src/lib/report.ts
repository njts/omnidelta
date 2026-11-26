import type { Board } from "../api/api.gen";
import type { Card, Finding } from "../api/model.gen";
import { boardOrder } from "./board";

const closed = new Set(["done", "dismissed"]);

/** A security card with the advisories its code reaches. */
export interface Vulnerability {
  card: Card;
  reached: Finding[];
  unclear: number;
  unreached: number;
}

/** What a report lists, each open card in one place only. */
export interface ReportSections {
  actNow: Card[]; // breaking, or with a date to act by
  vulnerabilities: Vulnerability[]; // libraries with advisories, those the code reaches first
  needsYou: Card[]; // too unsure to act on without a person
  worthDoing: Card[];
}

/**
 * Sorts a board's open cards into a report's sections. A security card
 * with advisories goes under vulnerabilities; otherwise a card waiting in
 * Needs you goes there, whatever its verdict; then breaking and dated cards
 * are to act on now, and the rest worth doing. Ignored cards are left out.
 */
// Below this, Jev's verdict waits for a person, as on the board.
const sureAt = 0.67;

export function reportSections(board: Board): ReportSections {
  const out: ReportSections = { actNow: [], vulnerabilities: [], needsYou: [], worthDoing: [] };
  for (const col of board.columns) {
    if (closed.has(col.key)) continue;
    for (const card of col.cards) {
      if (card.kind === "security" && card.findings?.length) {
        const f = card.findings;
        out.vulnerabilities.push({
          card,
          reached: f.filter((x) => x.reach === "reachable"),
          unclear: f.filter((x) => x.reach === "unclear").length,
          unreached: f.filter((x) => x.reach === "not_reachable").length,
        });
      } else if (col.key === "needs_you" || card.confidence < sureAt) {
        // Jev was not sure: a person decides, whatever the verdict.
        out.needsYou.push(card);
      } else if (card.verdict === "breaking" || card.verdict === "act_by_date") {
        out.actNow.push(card);
      } else if (card.verdict === "worth_implementing") {
        out.worthDoing.push(card);
      }
    }
  }
  out.actNow.sort(boardOrder);
  out.needsYou.sort(boardOrder);
  out.worthDoing.sort(boardOrder);
  out.vulnerabilities.sort(
    (a, b) => b.reached.length - a.reached.length || b.unclear - a.unclear || a.card.title.localeCompare(b.card.title),
  );
  return out;
}
