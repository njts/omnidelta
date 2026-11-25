import type { ReactNode } from "react";
import type { Tone } from "../lib/updates";

/** A status: a small square in the status's colour, then the word, which always says it. */
export function Status({ tone, children }: { tone: Tone; children: ReactNode }) {
  return (
    <span className={`status status-${tone}`}>
      <span className="status-mark" aria-hidden="true" />
      {children}
    </span>
  );
}
