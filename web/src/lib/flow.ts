import type { AppUpdates } from "../api/api.gen";
import type { Column, ItemKind, StackItem } from "../api/model.gen";
import { boardColumns, boardItems, type BoardItem } from "./board";
import { itemState, type Tone } from "./updates";

/**
 * The stack flow: where an app's changes come from, what it depends on,
 * and where each update stands. Three columns, read left to right:
 * sources, the stack grouped by kind, and the stages of an update. Links
 * join a source to the dependencies it speaks for, and a dependency to
 * the stage of each of its updates. Positions are computed here, so the
 * picture is the same on every screen and can be tested.
 */

export const flowSize = {
  sourceWidth: 232,
  depWidth: 264,
  stageWidth: 184,
  gap: 120, // between columns, where the links run
  row: 48, // a node and the space under it
  node: 40,
  head: 32, // a kind's heading in the stack column
  stage: 56,
  top: 40, // room for the column headings
};

export interface FlowSource {
  id: string;
  url: string;
  title: string;
  host: string;
  unsure: boolean; // the decider was not sure it is official
  y: number;
}

export interface FlowDep {
  id: string; // the dependency key, as updates name it: PyPI:openai
  item: StackItem;
  y: number;
  items: BoardItem[]; // its updates, open or closed lately
  tone?: Tone; // the most pressing of their statuses
  covered: boolean; // an official source was found
}

export interface FlowStage {
  key: Column;
  label: string;
  y: number;
  count: number;
  live: boolean; // an update in it is running now
}

export interface FlowLink {
  id: string;
  kind: "source" | "update";
  from: { x: number; y: number };
  to: { x: number; y: number };
  ends: string[]; // the node ids it joins, to light it with either
  tone?: Tone;
  live: boolean;
  unsure: boolean;
}

export interface FlowLayout {
  width: number;
  height: number;
  x: { source: number; dep: number; stage: number };
  heads: { label: string; y: number }[];
  sources: FlowSource[];
  deps: FlowDep[];
  stages: FlowStage[];
  links: FlowLink[];
}

const kinds: { kind: ItemKind; label: string }[] = [
  { kind: "runtime", label: "Runtimes" },
  { kind: "service", label: "Services" },
  { kind: "platform", label: "Platforms" },
  { kind: "library", label: "Libraries" },
  { kind: "image", label: "Container images" },
  { kind: "action", label: "CI actions" },
];

// The order of urgency among statuses, for a dependency's own mark.
const toneRank: Record<Tone, number> = { failure: 0, attention: 1, working: 2, quiet: 3, done: 4 };

const host = (u: string) => {
  try {
    return new URL(u).hostname.replace(/^www\./, "");
  } catch {
    return u;
  }
};

// Shared sources that no single item names: they read every library, or every release cycle.
const eolSource = { id: "eol", url: "https://endoflife.date", title: "End-of-life dates", host: "endoflife.date", unsure: false };
const osvSource = { id: "osv", url: "https://osv.dev", title: "Known vulnerabilities", host: "osv.dev", unsure: false };
const advised = new Set(["npm", "PyPI", "Go", "crates.io", "RubyGems", "Maven", "NuGet", "Packagist"]);

export function flowLayout(stack: StackItem[], g: AppUpdates | undefined): FlowLayout {
  const s = flowSize;
  const x = { source: 0, dep: s.sourceWidth + s.gap, stage: s.sourceWidth + s.gap + s.depWidth + s.gap };

  // The stack column: confirmed items by kind, each kind under its heading.
  const byDep = new Map<string, BoardItem[]>();
  if (g) {
    for (const list of boardItems([g]).values()) {
      for (const b of list) {
        const key = b.card.dependency ?? "";
        byDep.set(key, [...(byDep.get(key) ?? []), b]);
      }
    }
  }
  const heads: FlowLayout["heads"] = [];
  const deps: FlowDep[] = [];
  let y = s.top;
  for (const { kind, label } of kinds) {
    const list = stack.filter((i) => i.kind === kind && i.state === "confirmed");
    if (list.length === 0) continue;
    heads.push({ label, y });
    y += s.head;
    for (const item of list) {
      const id = `${item.ecosystem}:${item.name}`;
      const items = byDep.get(id) ?? [];
      const tones = items.map((b) => itemState(b.item).tone).sort((a, b) => toneRank[a] - toneRank[b]);
      deps.push({ id, item, y, items, tone: tones[0], covered: item.coverage === "watched" });
      y += s.row;
    }
  }
  const depsBottom = y;

  // The sources column: each source once, placed level with the dependencies it speaks for.
  const linksTo = new Map<string, { source: Omit<FlowSource, "y">; deps: FlowDep[] }>();
  const add = (src: Omit<FlowSource, "y">, d: FlowDep) => {
    const entry = linksTo.get(src.id) ?? { source: src, deps: [] };
    entry.deps.push(d);
    linksTo.set(src.id, entry);
  };
  for (const d of deps) {
    for (const src of d.item.sources ?? []) {
      if (src.status === "rejected") continue;
      add({ id: src.url, url: src.url, title: src.title || host(src.url), host: host(src.url), unsure: src.status === "unsure" }, d);
    }
    if (d.item.eolUrl) add(eolSource, d);
    if (d.item.kind === "library" && d.item.version && advised.has(d.item.ecosystem)) add(osvSource, d);
  }
  // Packed from the top in the order of the dependencies they speak for, so lines cross little.
  const centre = (list: FlowDep[]) => list.reduce((n, d) => n + d.y, 0) / list.length;
  const placed = [...linksTo.values()].sort((a, b) => centre(a.deps) - centre(b.deps));
  const sources: FlowSource[] = placed.map(({ source }, i) => ({ ...source, y: s.top + s.head + i * s.row }));
  const sourcesBottom = s.top + s.head + placed.length * s.row;

  // The stages column: the board's columns in order, at the top, read as one sequence.
  const all = deps.flatMap((d) => d.items);
  const stages: FlowStage[] = boardColumns.map((c, i) => {
    const here = all.filter((b) => b.card.column === c.key);
    return {
      key: c.key,
      label: c.label,
      y: s.top + s.head + i * (s.stage + s.row),
      count: here.length,
      live: here.some((b) => b.card.work?.state === "running"),
    };
  });

  const links: FlowLink[] = [];
  const mid = s.node / 2;
  for (const { source, deps: ds } of placed) {
    const src = sources.find((x2) => x2.id === source.id);
    if (!src) continue;
    for (const d of ds) {
      links.push({
        id: `${src.id}>${d.id}`,
        kind: "source",
        from: { x: x.source + s.sourceWidth, y: src.y + mid },
        to: { x: x.dep, y: d.y + mid },
        ends: [src.id, d.id],
        live: false,
        unsure: src.unsure,
      });
    }
  }
  for (const d of deps) {
    for (const b of d.items) {
      const stage = stages.find((st) => st.key === b.card.column);
      if (!stage) continue;
      links.push({
        id: `${d.id}>${b.card.id}`,
        kind: "update",
        from: { x: x.dep + s.depWidth, y: d.y + mid },
        to: { x: x.stage, y: stage.y + s.stage / 2 },
        ends: [d.id, `stage:${stage.key}`],
        tone: itemState(b.item).tone,
        live: b.card.work?.state === "running",
        unsure: false,
      });
    }
  }

  const bottom = Math.max(depsBottom, sourcesBottom, ...stages.map((st) => st.y + s.stage));
  return { width: x.stage + s.stageWidth, height: bottom + s.row / 2, x, heads, sources, deps, stages, links };
}

/** A link as a curve that leaves and arrives level, so lines from one node fan out evenly. */
export function linkPath(l: FlowLink): string {
  const bend = (l.to.x - l.from.x) / 2;
  return `M ${l.from.x} ${l.from.y} C ${l.from.x + bend} ${l.from.y}, ${l.to.x - bend} ${l.to.y}, ${l.to.x} ${l.to.y}`;
}
