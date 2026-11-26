import { describe, expect, it } from "vitest";
import type { Board } from "../api/api.gen";
import type { Card, Finding } from "../api/model.gen";
import { reportSections } from "./report";

const card = (id: number, over: Partial<Card> = {}): Card => ({
  id, workspaceId: 1, title: `card ${id}`, summary: "", kind: "api_change", verdict: "worth_implementing",
  confidence: 0.8, column: "new", evidence: [], sourceUrl: "", createdAt: "", updatedAt: "", ...over,
});

const finding = (id: string, reach: Finding["reach"]): Finding => ({ id, summary: id, url: "", reach, reachP: 0.9 });

const board = (cards: Card[]): Board => ({
  workspace: { id: 1, owner: "pallets", repo: "flask", createdAt: "", mapState: "mapped", reportOnly: true, watching: true, autoUpdate: false },
  columns: (["new", "needs_you", "do_it", "in_review", "done", "dismissed"] as const).map((key) => ({
    key, label: key, cards: cards.filter((c) => c.column === key),
  })),
});

describe("reportSections", () => {
  it("lists each open card once, in the section that says what to do", () => {
    const s = reportSections(
      board([
        card(1, { verdict: "act_by_date", deadline: "2026-12-01T00:00:00Z" }),
        card(2, { verdict: "breaking" }),
        card(3, { verdict: "breaking", column: "needs_you" }), // unsure: a person decides
        card(4, { kind: "security", findings: [finding("GHSA-a", "not_reachable")] }),
        card(5, { kind: "security", findings: [finding("GHSA-b", "reachable"), finding("GHSA-c", "unclear")] }),
        card(6),
        card(7, { verdict: "ignore" }),
        card(8, { verdict: "breaking", column: "done" }),
        card(9, { kind: "security", verdict: "worth_implementing" }), // read from release notes: no advisories
        card(10, { verdict: "breaking", confidence: 0.38 }), // judged unsure, though not moved: a person decides
      ]),
    );
    expect(s.actNow.map((c) => c.id)).toEqual([2, 1]);
    expect(s.needsYou.map((c) => c.id).sort((a, b) => a - b)).toEqual([3, 10]);
    expect(s.worthDoing.map((c) => c.id)).toEqual([6, 9]);
    expect(s.vulnerabilities.map((v) => [v.card.id, v.reached.length, v.unclear, v.unreached])).toEqual([
      [5, 1, 1, 0],
      [4, 0, 0, 1],
    ]);
  });
});
