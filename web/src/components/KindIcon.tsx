import { CalendarX2, CircleArrowUp, ClockAlert, CodeXml, Receipt, ShieldAlert, type LucideIcon } from "lucide-react";

// Each kind of change as a line icon, beside the words that say it.
const kinds: Record<string, { Icon: LucideIcon; label: string }> = {
  security: { Icon: ShieldAlert, label: "Security" },
  end_of_life: { Icon: CalendarX2, label: "End of life" },
  deprecation: { Icon: ClockAlert, label: "Deprecation" },
  api_change: { Icon: CodeXml, label: "API change" },
  feature: { Icon: CircleArrowUp, label: "Feature" },
  pricing: { Icon: Receipt, label: "Pricing" },
};

/** The icon for a kind of change, named for screen readers; nothing for a kind it does not know. */
export function KindIcon({ kind }: { kind: string }) {
  const k = kinds[kind];
  if (!k) return null;
  return <k.Icon className="icon kind-icon" role="img" aria-label={k.label} strokeWidth={1.75} />;
}
