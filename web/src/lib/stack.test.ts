import { describe, expect, it } from "vitest";
import type { StackItem, Workspace } from "../api/model.gen";
import { blobURL, groupItems, itemNote, proposedCount, shortSha, versionText, watchedCount } from "./stack";

const ws: Workspace = {
  id: 1,
  owner: "njts",
  repo: "omnidelta-demo",
  createdAt: "2026-11-25T00:00:00Z",
  mapState: "mapped",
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
});
