// A small Markdown reader for Omnidelta's own docs, the files in the repo's
// docs folder and INSTALL.md: headings, paragraphs, lists with one level of
// nesting, tables, fenced code, quotes, rules and images. It returns a tree
// the page renders as React elements, so no HTML is ever inserted. HTML
// lines, which only GitHub needs, are left out.

export type Inline =
  | { t: "text"; v: string }
  | { t: "code"; v: string }
  | { t: "strong"; c: Inline[] }
  | { t: "em"; c: Inline[] }
  | { t: "link"; href: string; c: Inline[] }
  | { t: "image"; src: string; alt: string };

export type Align = "left" | "right" | "center" | undefined;

export interface ListItem {
  c: Inline[];
  sub?: ListBlock;
}

export interface ListBlock {
  t: "list";
  ordered: boolean;
  start: number;
  items: ListItem[];
}

export type Block =
  | { t: "heading"; level: number; id: string; text: string; c: Inline[] }
  | { t: "para"; c: Inline[] }
  | ListBlock
  | { t: "table"; align: Align[]; head: Inline[][]; rows: Inline[][][] }
  | { t: "code"; lang: string; v: string }
  | { t: "quote"; c: Block[] }
  | { t: "image"; src: string; alt: string }
  | { t: "rule" };

const headingRE = /^(#{1,4})\s+(.+?)\s*#*\s*$/;
const fenceRE = /^(```+|~~~+)\s*([\w+-]*)\s*$/;
const itemRE = /^(\s*)([-*+]|\d+[.)])\s+(.*)$/;
const ruleRE = /^\s*([-*_])(\s*\1){2,}\s*$/;
const imageLineRE = /^!\[([^\]]*)\]\(([^)\s]+)(?:\s+"[^"]*")?\)\s*$/;
const tableSepRE = /^\s*\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)*\|?\s*$/;
const htmlRE = /^\s*<\/?[a-zA-Z][^>]*>/;

/** The id GitHub gives a heading, so links into a page work there and here. */
export function slugOf(text: string): string {
  return text
    .toLowerCase()
    .trim()
    .replace(/[^\p{L}\p{N}\s_-]/gu, "")
    .replace(/\s/g, "-");
}

/** The plain text of inline content, as a table of contents shows it. */
export function plainText(c: Inline[]): string {
  return c
    .map((x) => {
      switch (x.t) {
        case "text":
        case "code":
          return x.v;
        case "image":
          return x.alt;
        default:
          return plainText(x.c);
      }
    })
    .join("");
}

// Code spans, images, links, strong and emphasis, in that order of precedence.
const inlineRE =
  /(`+)([\s\S]*?[^`])\1(?!`)|!\[([^\]]*)\]\(([^)\s]+)(?:\s+"[^"]*")?\)|\[((?:[^[\]]|\[[^\]]*\])+)\]\(([^)\s]+)(?:\s+"[^"]*")?\)|\*\*(?=\S)([\s\S]+?)\*\*|(?<![\w*])\*(?=\S)([^*]+?)\*(?![\w*])/g;

/** Inline Markdown as a list of spans. */
export function parseInline(s: string): Inline[] {
  const out: Inline[] = [];
  const text = (v: string) => {
    if (!v) return;
    const last = out[out.length - 1];
    if (last?.t === "text") last.v += v;
    else out.push({ t: "text", v });
  };
  let at = 0;
  for (const m of s.matchAll(inlineRE)) {
    text(s.slice(at, m.index));
    if (m[1] !== undefined) out.push({ t: "code", v: (m[2] ?? "").replace(/^ (.*) $/, "$1") });
    else if (m[4] !== undefined) out.push({ t: "image", alt: m[3] ?? "", src: m[4] });
    else if (m[6] !== undefined) out.push({ t: "link", href: m[6], c: parseInline(m[5] ?? "") });
    else if (m[7] !== undefined) out.push({ t: "strong", c: parseInline(m[7]) });
    else if (m[8] !== undefined) out.push({ t: "em", c: parseInline(m[8]) });
    at = (m.index ?? 0) + m[0].length;
  }
  text(s.slice(at));
  return out;
}

const cells = (line: string) =>
  line
    .trim()
    .replace(/^\|/, "")
    .replace(/\|$/, "")
    .split(/(?<!\\)\|/)
    .map((c) => c.trim().replace(/\\\|/g, "|"));

const alignOf = (sep: string): Align => {
  const left = sep.startsWith(":");
  const right = sep.endsWith(":");
  return left && right ? "center" : right ? "right" : left ? "left" : undefined;
};

/** A Markdown document as blocks. Headings get GitHub's ids, numbered when repeated. */
export function parseMarkdown(src: string): Block[] {
  const lines = src.replace(/\r\n?/g, "\n").split("\n");
  const used = new Map<string, number>();
  const idFor = (text: string) => {
    const base = slugOf(text);
    const n = used.get(base) ?? 0;
    used.set(base, n + 1);
    return n === 0 ? base : `${base}-${n}`;
  };
  return blocks(lines, idFor);
}

function blocks(lines: string[], idFor: (text: string) => string): Block[] {
  const out: Block[] = [];
  let i = 0;
  const startsBlock = (line: string, next: string | undefined) =>
    headingRE.test(line) ||
    fenceRE.test(line.trim()) ||
    itemRE.test(line) ||
    ruleRE.test(line) ||
    line.trimStart().startsWith(">") ||
    imageLineRE.test(line.trim()) ||
    htmlRE.test(line) ||
    (line.trimStart().startsWith("|") && next !== undefined && tableSepRE.test(next));

  while (i < lines.length) {
    const line = lines[i] ?? "";
    const trimmed = line.trim();
    if (trimmed === "") {
      i++;
      continue;
    }

    const fence = fenceRE.exec(trimmed);
    if (fence) {
      const close = fence[1] ?? "```";
      const body: string[] = [];
      i++;
      while (i < lines.length && !(lines[i] ?? "").trim().startsWith(close)) body.push(lines[i++] ?? "");
      i++; // the closing fence
      out.push({ t: "code", lang: fence[2] ?? "", v: body.join("\n") });
      continue;
    }

    const h = headingRE.exec(line);
    if (h) {
      const c = parseInline(h[2] ?? "");
      const text = plainText(c);
      out.push({ t: "heading", level: (h[1] ?? "#").length, id: idFor(text), text, c });
      i++;
      continue;
    }

    if (ruleRE.test(line)) {
      out.push({ t: "rule" });
      i++;
      continue;
    }

    if (htmlRE.test(line)) {
      // GitHub's picture and image tags: the docs give the same image in Markdown when it matters here.
      while (i < lines.length && (lines[i] ?? "").trim() !== "") i++;
      continue;
    }

    const img = imageLineRE.exec(trimmed);
    if (img) {
      out.push({ t: "image", alt: img[1] ?? "", src: img[2] ?? "" });
      i++;
      continue;
    }

    if (trimmed.startsWith(">")) {
      const inner: string[] = [];
      while (i < lines.length && (lines[i] ?? "").trim().startsWith(">")) inner.push((lines[i++] ?? "").trim().replace(/^>\s?/, ""));
      out.push({ t: "quote", c: blocks(inner, idFor) });
      continue;
    }

    if (trimmed.startsWith("|") && tableSepRE.test(lines[i + 1] ?? "")) {
      const head = cells(line);
      const align = cells(lines[i + 1] ?? "").map(alignOf);
      const rows: Inline[][][] = [];
      i += 2;
      while (i < lines.length && (lines[i] ?? "").trim().startsWith("|")) {
        rows.push(cells(lines[i++] ?? "").map(parseInline));
      }
      out.push({ t: "table", align, head: head.map(parseInline), rows });
      continue;
    }

    const item = itemRE.exec(line);
    if (item && (item[1] ?? "").length < 2) {
      const ordered = /\d/.test(item[2] ?? "");
      const list: ListBlock = { t: "list", ordered, start: ordered ? parseInt(item[2] ?? "1", 10) : 1, items: [] };
      let current: ListItem | undefined;
      let sub: ListItem | undefined;
      while (i < lines.length) {
        const l = lines[i] ?? "";
        if (l.trim() === "") {
          // A blank line ends the list unless the next line carries it on.
          const next = lines[i + 1] ?? "";
          const m = itemRE.exec(next);
          if (m && ((m[1] ?? "").length >= 2 || /\d/.test(m[2] ?? "") === ordered)) {
            i++;
            continue;
          }
          break;
        }
        const m = itemRE.exec(l);
        if (m && (m[1] ?? "").length < 2) {
          if (/\d/.test(m[2] ?? "") !== ordered) break;
          current = { c: parseInline(m[3] ?? "") };
          sub = undefined;
          list.items.push(current);
          i++;
          continue;
        }
        if (m && current) {
          // A nested item, indented under the current one.
          const subOrdered = /\d/.test(m[2] ?? "");
          current.sub ??= { t: "list", ordered: subOrdered, start: subOrdered ? parseInt(m[2] ?? "1", 10) : 1, items: [] };
          sub = { c: parseInline(m[3] ?? "") };
          current.sub.items.push(sub);
          i++;
          continue;
        }
        if (/^\s+\S/.test(l) && current) {
          // A wrapped line carries on the item it is under.
          const target = sub ?? current;
          target.c = [...target.c, { t: "text", v: " " }, ...parseInline(l.trim())];
          i++;
          continue;
        }
        break;
      }
      out.push(list);
      continue;
    }

    const para: string[] = [];
    while (i < lines.length) {
      const l = lines[i] ?? "";
      if (l.trim() === "" || (para.length > 0 && startsBlock(l, lines[i + 1]))) break;
      para.push(l.trim());
      i++;
    }
    out.push({ t: "para", c: parseInline(para.join(" ")) });
  }
  return out;
}
