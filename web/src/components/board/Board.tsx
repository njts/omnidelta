import { useMemo, useState } from "react";
import {
  DndContext,
  DragOverlay,
  KeyboardSensor,
  PointerSensor,
  rectIntersection,
  useDroppable,
  useSensor,
  useSensors,
  type Announcements,
  type UniqueIdentifier,
} from "@dnd-kit/core";
import type { Board as BoardData, Column as BoardColumn } from "../../api/api.gen";
import type { Card, Column } from "../../api/model.gen";
import { findCard } from "../../lib/board";
import { CardOverlay, CardView, type Labels } from "./CardView";
import { columnCoordinates } from "./keyboard";

// What each column is for, shown while it is empty.
const emptyHints: Record<string, string> = {
  new: "New changes appear here as sources are read.",
  needs_you: "Cards Jev is unsure about wait here for you.",
  do_it: "Drag a card here to draft the fix as a pull request.",
  in_review: "Draft pull requests waiting for your review.",
  done: "Fixed or resolved.",
  dismissed: "Changes that do not affect this code.",
};

const archive = new Set<string>(["done", "dismissed"]);

function ColumnView({
  column,
  labels,
  onMove,
  onOpen,
}: {
  column: BoardColumn;
  labels: Labels;
  onMove: (cardId: number, to: Column) => void;
  onOpen: (card: Card) => void;
}) {
  const { setNodeRef, isOver } = useDroppable({ id: column.key });
  const compact = archive.has(column.key);
  const cls = ["column", compact && "column-archive", isOver && "drop-target"].filter(Boolean).join(" ");
  return (
    <section ref={setNodeRef} className={cls} aria-labelledby={`col-${column.key}`}>
      <h2 id={`col-${column.key}`}>
        {column.label} <span className="count">{column.cards.length}</span>
      </h2>
      {column.cards.length === 0 && <p className="column-hint">{emptyHints[column.key]}</p>}
      <ol className="cards">
        {column.cards.map((card) => (
          <CardView
            key={card.id}
            card={card}
            labels={labels}
            compact={compact}
            onMove={(to) => onMove(card.id, to)}
            onOpen={() => onOpen(card)}
          />
        ))}
      </ol>
    </section>
  );
}

export function Board({
  board,
  labels,
  onMove,
  onOpen,
}: {
  board: BoardData;
  labels: Labels;
  onMove: (cardId: number, to: Column) => void;
  onOpen: (card: Card) => void;
}) {
  const sensors = useSensors(
    useSensor(PointerSensor, { activationConstraint: { distance: 6 } }),
    useSensor(KeyboardSensor, { coordinateGetter: columnCoordinates }),
  );
  const [activeId, setActiveId] = useState<UniqueIdentifier | null>(null);
  const active: Card | undefined = activeId === null ? undefined : findCard(board, Number(activeId))?.card;

  const columnLabel = useMemo(() => new Map(labels.columns.map((c) => [c.key, c.label])), [labels.columns]);
  const titleOf = (id: UniqueIdentifier) => findCard(board, Number(id))?.card.title ?? "card";
  const columnOf = (id: UniqueIdentifier | undefined) => (id === undefined ? "" : (columnLabel.get(String(id)) ?? String(id)));

  const announcements: Announcements = {
    onDragStart: ({ active: a }) => `Picked up “${titleOf(a.id)}”. Use the left and right arrow keys to choose a column, space to drop, escape to cancel.`,
    onDragOver: ({ active: a, over }) => (over ? `“${titleOf(a.id)}” is over ${columnOf(over.id)}.` : `“${titleOf(a.id)}” is not over a column.`),
    onDragEnd: ({ active: a, over }) => (over ? `Dropped “${titleOf(a.id)}” in ${columnOf(over.id)}.` : `“${titleOf(a.id)}” was dropped outside the board.`),
    onDragCancel: ({ active: a }) => `Cancelled. “${titleOf(a.id)}” did not move.`,
  };

  return (
    <DndContext
      sensors={sensors}
      collisionDetection={rectIntersection}
      accessibility={{
        announcements,
        screenReaderInstructions: {
          draggable: "To move this card, press space or enter, then the left and right arrow keys. Press space to drop or escape to cancel.",
        },
      }}
      onDragStart={({ active: a }) => setActiveId(a.id)}
      onDragCancel={() => setActiveId(null)}
      onDragEnd={({ active: a, over }) => {
        setActiveId(null);
        if (over) onMove(Number(a.id), over.id as Column);
      }}
    >
      <div className="board">
        {board.columns.map((col) => (
          <ColumnView key={col.key} column={col} labels={labels} onMove={onMove} onOpen={onOpen} />
        ))}
      </div>
      <DragOverlay dropAnimation={null}>{active ? <CardOverlay card={active} labels={labels} /> : null}</DragOverlay>
    </DndContext>
  );
}

/** The board's frame while it loads: the same columns and headers, so nothing moves when cards arrive. */
export function BoardSkeleton({ columns }: { columns: { key: string; label: string }[] }) {
  return (
    <div className="board" aria-busy="true">
      <span className="visually-hidden">Loading the board</span>
      {columns.map((c) => (
        <section key={c.key} className={archive.has(c.key) ? "column column-archive" : "column"} aria-hidden="true">
          <h2>
            {c.label} <span className="count">–</span>
          </h2>
          <span className="skeleton-card" />
        </section>
      ))}
    </div>
  );
}
