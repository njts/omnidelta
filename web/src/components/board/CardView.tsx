import { Fragment, type KeyboardEvent, type PointerEvent } from "react";
import { useDraggable } from "@dnd-kit/core";
import * as DropdownMenu from "@radix-ui/react-dropdown-menu";
import * as Tooltip from "@radix-ui/react-tooltip";
import type { Label } from "../../api/api.gen";
import type { Card, Column } from "../../api/model.gen";
import { dueText, location, percent } from "../../lib/format";
import { Highlight } from "./Highlight";

export interface Labels {
  kinds: Map<string, string>;
  verdicts: Map<string, string>;
  columns: Label[];
}

const maxEvidence = 2;

// Controls inside a draggable card; keep their keys and presses from starting a drag.
const stop = (e: KeyboardEvent | PointerEvent) => e.stopPropagation();

/** A file path that may wrap after each slash instead of widening its column. */
function Path({ text }: { text: string }) {
  const parts = text.split("/");
  return parts.map((part, i) => (
    <Fragment key={i}>
      {part}
      {i < parts.length - 1 && (
        <>
          /<wbr />
        </>
      )}
    </Fragment>
  ));
}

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

function CardBody({ card, labels, compact, onMove }: { card: Card; labels: Labels; compact: boolean; onMove?: (column: Column) => void }) {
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
      <h3 className="card-title">{card.title}</h3>
      <p className="card-verdict">
        <span className={`verdict verdict-${card.verdict}`}>{labels.verdicts.get(card.verdict) ?? card.verdict}</span>
        {!compact && card.severity && <span className="card-note">{card.severity} severity</span>}
        {!compact && card.deadline && <span className="card-note">{dueText(card.deadline)}</span>}
      </p>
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

export function CardView({ card, labels, compact, onMove }: { card: Card; labels: Labels; compact: boolean; onMove: (column: Column) => void }) {
  const { attributes, listeners, setNodeRef, isDragging } = useDraggable({ id: card.id });
  const cls = ["card", compact && "card-compact", isDragging && "is-dragging"].filter(Boolean).join(" ");
  return (
    <li ref={setNodeRef} className={cls} {...attributes} {...listeners} aria-roledescription="card">
      <CardBody card={card} labels={labels} compact={compact} onMove={onMove} />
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
