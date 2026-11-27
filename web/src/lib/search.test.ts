import { describe, expect, it } from "vitest";
import { around, queryWords, rank, score, searchDocs } from "./search";

describe("score", () => {
  it("needs every word, and counts the title over the text", () => {
    const w = queryWords("Auto update");
    expect(score(w, "Auto-update and deploys")).toBeGreaterThan(score(w, "Pausing", "Auto-update stops on its own update"));
    expect(score(queryWords("pinecone missing"), "Pinecone", "code by meaning")).toBe(0);
    expect(score([], "Anything")).toBe(0);
  });
});

describe("around", () => {
  it("shows the words around the match, cut at words", () => {
    const text = "Every hour by default, Omnidelta reads each source again and keeps a snapshot. Only the text that is new goes to Claude.";
    const s = around(text, ["claude"], 48);
    expect(s).toContain("Claude");
    expect(s.startsWith("…")).toBe(true);
    expect(around("Short text.", ["short"])).toBe("Short text.");
  });
});

describe("rank", () => {
  const apps = ["omnidelta-demo", "console", "notes"];
  it("keeps the order and the limit for an empty query", () => {
    expect(rank(apps, "", (x) => x, undefined, 2)).toEqual(["omnidelta-demo", "console"]);
  });
  it("puts the best match first", () => {
    expect(rank(apps, "demo", (x) => x)).toEqual(["omnidelta-demo"]);
  });
});

describe("searchDocs", () => {
  it("finds a docs section by its words, with its page", () => {
    const hits = searchDocs("worker sprites");
    expect(hits.length).toBeGreaterThan(0);
    expect(hits[0]?.to).toMatch(/^\/docs/);
  });
  it("links a section by its anchor", () => {
    const hit = searchDocs("probability is not a promise")[0];
    expect(hit?.to).toBe("/docs/judgments#a-probability-is-not-a-promise");
  });
});
