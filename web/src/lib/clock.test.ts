import { describe, expect, it } from "vitest";
import { elapsed, until } from "./clock";

describe("clock words", () => {
  const now = new Date("2026-11-26T05:00:00Z");
  it("says how long a run has been going", () => {
    expect(elapsed("2026-11-26T04:59:48Z", now)).toBe("12s");
    expect(elapsed("2026-11-26T04:56:48Z", now)).toBe("3m 12s");
    expect(elapsed("2026-11-26T03:56:00Z", now)).toBe("1h 04m");
  });
  it("says when the next check is", () => {
    expect(until("2026-11-26T05:23:00Z", now)).toBe("in 23 min");
    expect(until("2026-11-26T05:00:30Z", now)).toBe("in under a minute");
    expect(until("2026-11-26T04:59:00Z", now)).toBe("due now");
    expect(until("2026-11-26T17:00:00Z", now)).toBe("in 12 h");
  });
});
