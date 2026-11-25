import type { KeyboardEvent, PointerEvent } from "react";
import { useDraggable } from "@dnd-kit/core";
import * as DropdownMenu from "@radix-ui/react-dropdown-menu";
import * as Tooltip from "@radix-ui/react-tooltip";
import type { Label } from "../../api/api.gen";
import type { Card, Column } from "../../api/model.gen";
import { dueText, location, percent } from "../../lib/format";
import { Path } from "../Path";
import { Highlight } from "./Highlight";

export interface Labels {
  kinds: Map<string, string>;
  verdicts: Map<string, string>;
  columns: Label[];
}

const maxEvidence = 2;

// Controls inside a draggable card; keep their keys and presses from starting a drag.
const stop = (e: KeyboardEvent | PointerEvent) => e.stopPropagation();

function MoveMenu({ card, labels, onMove }: { card: Card; labels: Labels; onMove: (column: Column) => void }) {
  return (
    <DropdownMenu.Root>
      <DropdownMenu.Trigger asChild>
        <button type="button" className="link-button card-move" aria-label={`Move “${card.title}” to another column`} onKeyDown={stop} onPointerDown={stop}>
          Move to…
        </button>
      </DropdownMenu.Trigger>
      <DropdownMenu.Portal>
        <DropdownMenu.Content className="menu" align="end" sideOffset={4}>
          <DropdownMenu.RadioGroup value={card.column} onValueChange={(v) => onMove(v as Column)}>
            {labels.columns.map((c) => (
              <DropdownMenu.RadioItem key={c.key} value={c.key} className="menu-item">
                {c.label}
                <DropdownMenu.ItemIndicator className="menu-current">now</DropdownMenu.ItemIndicator>
              </DropdownMenu.RadioItem>
            ))}
          </DropdownMenu.RadioGroup>
        </DropdownMenu.Content>
      </DropdownMenu.Portal>
    </DropdownMenu.Root>
  );
}

/** Where the fix for a card stands: drafting, a draft pull request, or why it failed. */
function WorkLine({ card }: { card: Card }) {
  const w = card.work;
  if (!w) return null;
  if (w.state === "running") return <p className="card-work looking">{w.step}</p>;
  if (w.state === "failed") return <p className="card-work card-work-failed">Could not draft the fix. {w.error}</p>;
  const pr = w.prState === "merged" ? `PR #${w.prNumber} merged` : w.prState === "closed" ? `PR #${w.prNumber} closed` : `Draft PR #${w.prNumber}`;
  return (
    <p className="card-work">
      {w.prUrl ? (
        <a href={w.prUrl} target="_blank" rel="noreferrer" onKeyDown={stop} onPointerDown={stop}>
          {pr}
        </a>
      ) : (
        "Fix drafted"
      )}
      {w.prState === "closed" ? (
        <span className="card-note"> without merging.</span>
      ) : (
        w.prState !== "merged" && w.tests && <span className="card-note"> {w.tests}</span>
      )}
    </p>
  );
}

function CardBody({
  card,
  labels,
  compact,
  onMove,
  onOpen,
}: {
  card: Card;
  labels: Labels;
  compact: boolean;
  onMove?: (column: Column) => void;
  onOpen?: () => void;
}) {
  const files = card.evidence.filter((e) => e.file);
  const shown = compact ? [] : files.slice(0, maxEvidence);
  return (
    <>
      <div className="card-top">
        <span className="card-kind">{labels.kinds.get(card.kind) ?? card.kind}</span>
        {onMove && <MoveMenu card={card} labels={labels} onMove={onMove} />}
        <Tooltip.Root>
          <Tooltip.Trigger asChild>
            <button type="button" className="pct" onKeyDown={stop} onPointerDown={stop}>
              {percent(card.confidence)}
            </button>
          </Tooltip.Trigger>
          <Tooltip.Portal>
            <Tooltip.Content className="tooltip" side="top" align="end" sideOffset={4}>
              The probability Jev gave this verdict. Below 67%, a card waits in Needs you.
            </Tooltip.Content>
          </Tooltip.Portal>
        </Tooltip.Root>
      </div>
      <h3 className="card-title">
        {onOpen ? (
          <button type="button" className="card-open" onClick={onOpen} onKeyDown={stop}>
            {card.title}
          </button>
        ) : (
          card.title
        )}
      </h3>
      <p className="card-verdict">
        <span className={`verdict verdict-${card.verdict}`}>{labels.verdicts.get(card.verdict) ?? card.verdict}</span>
        {!compact && card.severity && (
          <span className="card-note">
            {card.severity.charAt(0).toUpperCase() + card.severity.slice(1)} severity
          </span>
        )}
        {!compact && card.deadline && <span className="card-note">{dueText(card.deadline)}</span>}
      </p>
      {!compact && <WorkLine card={card} />}
      {shown.length > 0 && (
        <div className="evidence">
          {shown.map((e, i) => (
            <p key={i}>
              <span className="loc">
                <Path text={location(e)} />
              </span>
              {e.snippet && (
                <code>
                  <Highlight text={e.snippet} match={e.highlight} />
                </code>
              )}
            </p>
          ))}
          {files.length > maxEvidence && <p className="evidence-more">and {files.length - maxEvidence} more</p>}
        </div>
      )}
    </>
  );
}

export function CardView({
  card,
  labels,
  compact,
  onMove,
  onOpen,
}: {
  card: Card;
  labels: Labels;
  compact: boolean;
  onMove: (column: Column) => void;
  onOpen: () => void;
}) {
  const { attributes, listeners, setNodeRef, isDragging } = useDraggable({ id: card.id });
  const cls = ["card", compact && "card-compact", isDragging && "is-dragging"].filter(Boolean).join(" ");
  return (
    <li ref={setNodeRef} className={cls} {...attributes} {...listeners} aria-roledescription="card">
      <CardBody card={card} labels={labels} compact={compact} onMove={onMove} onOpen={onOpen} />
    </li>
  );
}

/** The card as it follows the pointer or the keys while dragging. */
export function CardOverlay({ card, labels }: { card: Card; labels: Labels }) {
  return (
    <div className="card card-overlay">
      <CardBody card={card} labels={labels} compact={false} />
    </div>
  );
}
