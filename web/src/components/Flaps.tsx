/**
 * A count on split flaps, like a departure board: one flap per digit, at
 * least two, the leading zero dimmed. Yellow digits mark the count that
 * asks for you. The label says what is counted; screen readers hear both.
 */
export function Flaps({ n, label, accent = false }: { n: number; label: string; accent?: boolean }) {
  const digits = String(Math.max(0, Math.min(Math.round(n), 99999)))
    .padStart(2, "0")
    .split("");
  const lead = n < 10 ? 1 : 0;
  return (
    <div className={accent ? "flaps flaps-accent" : "flaps"}>
      <span className="flap-digits" aria-hidden="true">
        {digits.map((d, i) => (
          <span key={i} className={i < lead ? "flap is-lead" : "flap"}>
            {d}
          </span>
        ))}
      </span>
      <span className="flap-label">
        <span className="visually-hidden">{n} </span>
        {label}
      </span>
    </div>
  );
}
