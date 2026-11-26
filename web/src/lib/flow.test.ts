import { describe, expect, it } from "vitest";
import type { AppUpdates } from "../api/api.gen";
import type { Card, StackItem } from "../api/model.gen";
import { flowLayout, flowSize, linkPath } from "./flow";

const item = (over: Partial<StackItem>): StackItem => ({
  id: 1,
  workspaceId: 1,
  kind: "library",
  ecosystem: "PyPI",
  name: "x",
  label: "x",
  version: "1.0.0",
  direct: true,
  dev: false,
  state: "confirmed",
  added: false,
  evidence: [],
  ...over,
});
const card = (over: Partial<Card>): Card => ({
  id: 1,
  workspaceId: 1,
  title: "t",
  summary: "",
  kind: "api_change",
  verdict: "breaking",
  confidence: 0.9,
  column: "new",
  evidence: [],
  sourceUrl: "",
  createdAt: "",
  updatedAt: "",
  ...over,
});

const stack = [
  item({
    kind: "runtime",
    ecosystem: "runtime",
    name: "python",
    label: "Python",
    version: "3.8",
    eolUrl: "https://endoflife.date/api/v1/products/python",
  }),
  item({
    name: "stripe",
    label: "stripe",
    coverage: "watched",
    sources: [
      {
        url: "https://github.com/stripe/stripe-python/blob/master/CHANGELOG.md",
        kind: "changelog",
        title: "CHANGELOG.md",
        foundBy: "",
        status: "official",
        probability: 0.97,
        decidedBy: "",
      },
      {
        url: "https://github.com/stripe/stripe-python/releases",
        kind: "releases",
        title: "Releases",
        foundBy: "",
        status: "unsure",
        probability: 0.5,
        decidedBy: "",
      },
      { url: "https://example.com/spam", kind: "page", title: "Spam", foundBy: "", status: "rejected", probability: 0.1, decidedBy: "" },
    ],
  }),
  item({ name: "jinja2", label: "Jinja2" }),
  item({ name: "gone", label: "gone", state: "removed" }),
];
const app: AppUpdates = {
  workspace: { id: 1, owner: "acme", repo: "shop", createdAt: "", mapState: "mapped", reportOnly: false, watching: true, autoUpdate: true },
  updates: [
    {
      name: "stripe",
      card: card({
        id: 5,
        dependency: "PyPI:stripe",
        target: "13.0.0",
        column: "do_it",
        work: { id: 1, state: "running", step: "Running the tests", startedAt: "" },
      }),
    },
  ],
  working: true,
};

describe("flowLayout", () => {
  const f = flowLayout(stack, app);

  it("lists the confirmed stack by kind, under headings", () => {
    expect(f.heads.map((h) => h.label)).toEqual(["Runtimes", "Libraries"]);
    expect(f.deps.map((d) => d.id)).toEqual(["runtime:python", "PyPI:stripe", "PyPI:jinja2"]);
  });

  it("joins each source to the dependencies it speaks for, once, leaving out rejected ones", () => {
    const sources = f.links.filter((l) => l.kind === "source").map((l) => l.id);
    expect(sources.sort()).toEqual(
      [
        "eol>runtime:python",
        "https://github.com/stripe/stripe-python/blob/master/CHANGELOG.md>PyPI:stripe",
        "https://github.com/stripe/stripe-python/releases>PyPI:stripe",
        "osv>PyPI:stripe",
        "osv>PyPI:jinja2",
      ].sort(),
    );
    expect(f.sources.find((s) => s.title === "Releases")?.unsure).toBe(true);
  });

  it("places sources level with their dependencies, never overlapping", () => {
    const ys = f.sources.map((s) => s.y);
    for (let i = 1; i < ys.length; i++) expect(ys[i]! - ys[i - 1]!).toBeGreaterThanOrEqual(flowSize.row);
  });

  it("runs a dependency's update to its stage, live while it runs", () => {
    const up = f.links.filter((l) => l.kind === "update");
    expect(up).toHaveLength(1);
    expect(up[0]).toMatchObject({ ends: ["PyPI:stripe", "stage:do_it"], live: true, tone: "working" });
    expect(f.stages.find((s) => s.key === "do_it")).toMatchObject({ count: 1, live: true });
    expect(f.deps.find((d) => d.id === "PyPI:stripe")?.tone).toBe("working");
  });

  it("draws a link as a level curve between its ends", () => {
    const l = f.links[0]!;
    expect(linkPath(l)).toMatch(new RegExp(`^M ${l.from.x} ${l.from.y} C .* ${l.to.x} ${l.to.y}$`));
  });
});
