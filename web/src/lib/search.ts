// What the command palette searches: the app's pages, the apps, their open
// updates, and every section of the docs. Each query word must appear in a
// result's title or its text; words in the title count more.
import { docPages, docPath } from "./docs";
import { parseMarkdown, plainText, type Block } from "./markdown";

export interface Hit {
  title: string;
  hint: string; // a second line: where it is, or the words around the match
  to: string; // the route it opens
}

/** A query's words, lowercased. */
export const queryWords = (q: string) => q.toLowerCase().split(/\s+/).filter(Boolean);

/** How well a title and its text answer the words: 0 when any word is missing. */
export function score(words: string[], title: string, text = ""): number {
  if (words.length === 0) return 0;
  const t = title.toLowerCase();
  const x = text.toLowerCase();
  let s = 0;
  for (const w of words) {
    if (t.startsWith(w)) s += 4;
    else if (t.includes(w)) s += 3;
    else if (x.includes(w)) s += 1;
    else return 0;
  }
  return s;
}

/** The words around the first match in a text, for a result's second line. */
export function around(text: string, words: string[], width = 96): string {
  const flat = text.replace(/\s+/g, " ").trim();
  const lower = flat.toLowerCase();
  const at = Math.min(...words.map((w) => lower.indexOf(w)).filter((i) => i >= 0), Infinity);
  if (!Number.isFinite(at) || flat.length <= width) return flat.slice(0, width);
  const start = Math.max(0, Math.min(at - width / 3, flat.length - width));
  const from = start > 0 ? flat.indexOf(" ", start) + 1 : 0;
  const end = from + width;
  let cut = flat.slice(from, end);
  // Cut at a word, unless the text ends within the width.
  if (end < flat.length && cut.lastIndexOf(" ") > width / 2) cut = cut.slice(0, cut.lastIndexOf(" "));
  return `${from > 0 ? "…" : ""}${cut}${end < flat.length ? "…" : ""}`;
}

function blockText(b: Block): string {
  switch (b.t) {
    case "para":
      return plainText(b.c);
    case "list":
      return b.items.map((it) => [plainText(it.c), ...(it.sub?.items.map((s) => plainText(s.c)) ?? [])].join(" ")).join(" ");
    case "table":
      return [...b.head, ...b.rows.flat()].map(plainText).join(" ");
    case "code":
      return b.v;
    case "quote":
      return b.c.map(blockText).join(" ");
    default:
      return "";
  }
}

interface Section {
  title: string;
  page: string;
  to: string;
  text: string;
}

// Each docs page as its sections: the page's own opening, then each heading with the text under it.
const sections: Section[] = docPages.flatMap((p) => {
  const out: Section[] = [];
  let cur: Section = { title: p.title, page: p.title, to: docPath(p), text: "" };
  for (const b of parseMarkdown(p.md)) {
    if (b.t === "heading" && (b.level === 2 || b.level === 3)) {
      out.push(cur);
      cur = { title: b.text, page: p.title, to: `${docPath(p)}#${b.id}`, text: "" };
    } else if (b.t !== "heading") {
      cur.text += ` ${blockText(b)}`;
    }
  }
  out.push(cur);
  return out;
});

/** The docs sections that answer a query, best first. */
export function searchDocs(q: string, limit = 6): Hit[] {
  const words = queryWords(q);
  return sections
    .map((s) => ({ s, n: score(words, s.title, s.text) }))
    .filter((x) => x.n > 0)
    .sort((a, b) => b.n - a.n)
    .slice(0, limit)
    .map(({ s }) => ({
      title: s.title === s.page ? s.page : `${s.title}`,
      hint: s.title === s.page ? around(s.text, words) : `${s.page}: ${around(s.text, words)}`,
      to: s.to,
    }));
}

/** Items that answer a query, best first; all of them, in order, when the query is empty. */
export function rank<T>(items: T[], q: string, title: (x: T) => string, text: (x: T) => string = () => "", limit = 6): T[] {
  const words = queryWords(q);
  if (words.length === 0) return items.slice(0, limit);
  return items
    .map((x) => ({ x, n: score(words, title(x), text(x)) }))
    .filter((r) => r.n > 0)
    .sort((a, b) => b.n - a.n)
    .slice(0, limit)
    .map((r) => r.x);
}
