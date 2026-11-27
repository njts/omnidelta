import type { ReactNode } from "react";
import type { Tone } from "../lib/updates";

/** A status in a word, on a tint of its colour with a dot: orange asks, red failed, green worked, grey is quiet. */
export function Chip({ tone, children }: { tone: Tone; children: ReactNode }) {
  return (
    <span className="tag" data-tone={tone}>
      {children}
    </span>
  );
}
