import { describe, expect, it } from "vitest";
import { dueText, formatDate, location, percent } from "./format";

describe("format", () => {
  it("writes dates and percentages the house way", () => {
    expect(formatDate("2024-10-07T00:00:00Z")).toBe("7 Oct 2024");
    expect(formatDate("2023-09-11T00:00:00Z")).toBe("11 Sep 2023");
    expect(formatDate("2026-12-31T23:30:00-05:00")).toBe("1 Jan 2027"); // dates are UTC
    expect(formatDate("soon")).toBe("soon");
    expect(percent(0.966)).toBe("97%");
    expect(percent(1)).toBe(">99%");
    expect(percent(0.996)).toBe(">99%");
    expect(percent(0)).toBe("<1%");
    expect(percent(0.48)).toBe("48%");
  });

  it("says whether a deadline has passed", () => {
    const now = new Date("2026-11-25T00:00:00Z");
    expect(dueText("2024-10-07T00:00:00Z", now)).toBe("overdue since 7 Oct 2024");
    expect(dueText("2026-12-01T00:00:00Z", now)).toBe("due 1 Dec 2026");
  });

  it("formats evidence locations", () => {
    expect(location({ file: "web/src/receipt.js", line: 6 })).toBe("web/src/receipt.js:6");
    expect(location({ file: "fly.toml" })).toBe("fly.toml");
    expect(location({})).toBe("");
  });
});
