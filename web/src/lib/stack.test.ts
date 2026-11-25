import { describe, expect, it } from "vitest";
import type { StackItem, Workspace } from "../api/model.gen";
import { blobURL, coverageCounts, groupItems, itemNote, proposedCount, shortSha, sourceLabel, versionText, watchedCount } from "./stack";

const ws: Workspace = {
  id: 1,
  owner: "njts",
  repo: "omnidelta-demo",
  createdAt: "2026-11-25T00:00:00Z",
  mapState: "mapped",
  reportOnly: false,
  watching: true,
  autoUpdate: false,
  commitSha: "48970936f09b3357b85d77d886993b2de22951e3",
};

function item(over: Partial<StackItem>): StackItem {
  return {
    id: 1,
    workspaceId: 1,
    kind: "library",
    ecosystem: "npm",
    name: "lodash",
    label: "lodash",
    version: "4.17.20",
    direct: true,
    dev: false,
    state: "proposed",
    added: false,
    evidence: [],
    ...over,
  };
}

describe("stack", () => {
  it("links evidence to the mapped commit", () => {
    expect(blobURL(ws, "api/crumb/orders.py", 11)).toBe(
      "https://github.com/njts/omnidelta-demo/blob/48970936f09b3357b85d77d886993b2de22951e3/api/crumb/orders.py#L11",
    );
    expect(blobURL({ ...ws, commitSha: "" }, "a b/#.txt")).toBe("https://github.com/njts/omnidelta-demo/blob/HEAD/a%20b/%23.txt");
    expect(shortSha(ws.commitSha)).toBe("4897093");
  });

  it("shows versions and notes", () => {
    expect(versionText(item({}))).toBe("4.17.20");
    expect(versionText(item({ version: "", constraint: ">=3.10" }))).toBe(">=3.10");
    expect(versionText(item({ kind: "service", version: "2020-08-27" }))).toBe("API 2020-08-27");
    expect(versionText(item({ kind: "platform", version: "" }))).toBe("");
    expect(itemNote(item({ dev: true }))).toBe("npm, development only");
    expect(itemNote(item({ kind: "platform", ecosystem: "github-actions", dev: true }))).toBe("CI only");
    expect(itemNote(item({ kind: "service", ecosystem: "service", added: true }))).toBe("Added by you");
    expect(itemNote(item({ kind: "runtime", ecosystem: "runtime" }))).toBe("");
    expect(itemNote(item({ kind: "service", ecosystem: "env" }))).toMatch(/^Read from the environment/);
  });

  it("groups and counts items", () => {
    const items = [
      item({ id: 1, kind: "runtime" }),
      item({ id: 2 }),
      item({ id: 3, direct: false }),
      item({ id: 4, state: "removed" }),
      item({ id: 5, state: "confirmed" }),
    ];
    const groups = groupItems(items, [
      { key: "runtime", label: "Runtimes" },
      { key: "library", label: "Libraries" },
      { key: "image", label: "Container images" },
    ]);
    expect(groups.map((g) => [g.kind.key, g.direct.length, g.indirect.length])).toEqual([
      ["runtime", 1, 0],
      ["library", 3, 1],
      ["image", 0, 0],
    ]);
    expect(watchedCount(items)).toBe(3);
    expect(proposedCount(items)).toBe(2);
  });

  it("names sources and counts coverage", () => {
    const src = { url: "", kind: "", title: "", foundBy: "", status: "official" as const, probability: 0.9, decidedBy: "jev-1.14.0" };
    expect(sourceLabel({ ...src, kind: "releases", url: "https://github.com/a/b/releases" })).toBe("Releases");
    const releases = { ...src, kind: "releases", url: "https://github.com/actions/runner-images/releases", title: "actions/runner-images releases" };
    expect(sourceLabel(releases, item({ kind: "platform", name: "runner" }))).toBe("actions/runner-images releases");
    expect(sourceLabel({ ...releases, url: "https://github.com/actions/checkout/releases" }, item({ kind: "action", name: "actions/checkout" }))).toBe("Releases");
    expect(sourceLabel({ ...src, kind: "changelog", url: "https://github.com/a/b/blob/main/CHANGELOG.md" })).toBe("CHANGELOG.md");
    expect(sourceLabel({ ...src, kind: "eol", url: "https://endoflife.date/python" })).toBe("endoflife.date");
    expect(sourceLabel({ ...src, kind: "page", url: "https://docs.stripe.com/upgrades", title: "Stripe API upgrades" })).toBe("Stripe API upgrades");
    expect(sourceLabel({ ...src, kind: "page", url: "https://www.example.com/x" })).toBe("example.com");
    const items = [
      item({ id: 1, state: "confirmed", coverage: "watched" }),
      item({ id: 2, state: "confirmed", coverage: "looking" }),
      item({ id: 3, state: "confirmed", coverage: "not_found" }),
      item({ id: 4, state: "confirmed", coverage: "unsure" }),
      item({ id: 5, state: "removed" }),
    ];
    expect(coverageCounts(items)).toEqual({ watched: 1, looking: 1, missing: 2 });
  });
});
