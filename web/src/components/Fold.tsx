import { ChevronRight } from "lucide-react";
import { useId, useState, type ReactNode } from "react";

/**
 * A section that folds: its title and a count stay in view, and the rest
 * opens on a press. What matters now starts open; the rest waits closed.
 */
export function Fold({
  title,
  count,
  hint,
  open: openAtFirst = false,
  now = false,
  action,
  children,
}: {
  title: ReactNode;
  count?: number;
  hint?: ReactNode; // one line under the title, while open
  open?: boolean; // open at first
  now?: boolean; // its count asks for you: on the yellow ground
  action?: ReactNode; // beside the title, while open
  children: ReactNode;
}) {
  const [open, setOpen] = useState(openAtFirst);
  const id = useId();
  return (
    <section className={now ? "fold is-now" : "fold"}>
      <header className="fold-head">
        <h2 className="fold-title">
          <button type="button" className="fold-toggle" aria-expanded={open} aria-controls={id} onClick={() => setOpen(!open)}>
            <ChevronRight className="icon fold-chevron" aria-hidden="true" strokeWidth={2} />
            {title}
            {count !== undefined && <span className="fold-count">{count}</span>}
          </button>
        </h2>
        {open && action}
      </header>
      <div id={id} className="fold-body" hidden={!open}>
        {open && hint && <p className="fold-hint">{hint}</p>}
        {open && children}
      </div>
    </section>
  );
}
