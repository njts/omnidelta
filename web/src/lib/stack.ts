import type { Label } from "../api/api.gen";
import type { StackItem, Workspace } from "../api/model.gen";

/** The first seven characters of a commit id, as GitHub shows it. */
export const shortSha = (sha?: string): string => (sha ? sha.slice(0, 7) : "");

/** The GitHub page for a file, at its line, as of the commit the stack was mapped from. */
export function blobURL(ws: Workspace, file: string, line?: number): string {
  const ref = ws.commitSha || "HEAD";
  const path = file.split("/").map(encodeURIComponent).join("/");
  return `https://github.com/${ws.owner}/${ws.repo}/blob/${ref}/${path}${line ? `#L${line}` : ""}`;
}

/** The version as shown: exact when known, otherwise the requirement as written. */
export function versionText(it: StackItem): string {
  if (it.kind === "service" && it.version) return `API ${it.version}`;
  return it.version || it.constraint || "";
}

/** The line under an item's name: its registry and how it is used. */
export function itemNote(it: StackItem): string {
  if (it.ecosystem === "env") return "Read from the environment. Not a service Omnidelta knows: keep it if it is one you call.";
  const parts: string[] = [];
  if (it.kind === "library") parts.push(it.ecosystem);
  if (it.dev) parts.push(it.kind === "library" ? "development only" : it.kind === "service" ? "tests only" : "CI only");
  if (it.added) parts.push("added by you");
  const s = parts.join(", ");
  return it.kind === "library" ? s : s.charAt(0).toUpperCase() + s.slice(1);
}

export interface ItemGroup {
  kind: Label;
  direct: StackItem[];
  indirect: StackItem[]; // packages only in lockfiles
}

/** Splits items into the groups the confirm screen shows, in the order of kinds. */
export function groupItems(items: StackItem[], kinds: Label[]): ItemGroup[] {
  return kinds.map((kind) => {
    const of = items.filter((it) => it.kind === kind.key);
    return { kind, direct: of.filter((it) => it.direct), indirect: of.filter((it) => !it.direct) };
  });
}

/** How many items Omnidelta will watch: the ones named by the repo and not removed. */
export const watchedCount = (items: StackItem[]): number =>
  items.filter((it) => it.direct && it.state !== "removed").length;

/** How many items wait for a decision. */
export const proposedCount = (items: StackItem[]): number =>
  items.filter((it) => it.direct && it.state === "proposed").length;
