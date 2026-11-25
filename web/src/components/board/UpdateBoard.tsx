import { useMemo, useState, type KeyboardEvent } from "react";
import {
  DndContext,
  DragOverlay,
  KeyboardSensor,
  PointerSensor,
  rectIntersection,
  useDraggable,
  useDroppable,
  useSensor,
  useSensors,
  type Announcements,
} from "@dnd-kit/core";
import type { AppUpdates } from "../../api/api.gen";
import type { Column } from "../../api/model.gen";
import { boardColumns, boardItems, columnLabel, dropsFor, type BoardColumn, type BoardItem, type Drop } from "../../lib/board";
import { percent } from "../../lib/format";
import { changeText, itemState, shortTitle } from "../../lib/updates";
import { Status } from "../Status";
import { InlineCode } from "../update/Evidence";
import { columnCoordinates } from "./keyboard";

// A column shows the first few; the rest wait behind a button. Done and Skipped show fewer.
const openShown = 12;
const closedShown = 6;

const idOf = (b: BoardItem) => String(b.card.id);

/** What a card says: its app, the upgrade, the change, and where it stands. */
function CardBody({ b, showApp }: { b: BoardItem; showApp: boolean }) {
  const u = b.item.lead;
  const st = itemState(b.item);
  const w = st.card.work;
  const change = changeText(u);
  const n = b.item.more.length + 1;
  // One quiet figure at the right: the pull request, or how sure Jev is when it is not.
  let figure = "";
  if (w?.prNumber) figure = `#${w.prNumber}`;
  else if (st.card.column === "needs_you" && !w) figure = percent(st.card.confidence);
  return (
    <>
      {showApp && <span className="b-app">{b.app.workspace.repo}</span>}
      <span className="b-what">
        <span className="b-name">{u.name}</span>
        {change && <span className="u-change">{change}</span>}
      </span>
      <span className="b-title">
        {n > 1 && <span className="u-more">{n} changes. </span>}
        <InlineCode text={shortTitle(u.card.title, u.name)} />
      </span>
      <span className="b-foot">
        <Status tone={st.tone}>{st.label}</Status>
        {figure && <span className="b-figure">{figure}</span>}
      </span>
      {st.step && <span className="b-step">{st.step}</span>}
    </>
  );
}

function BoardCard({
  b,
  showApp,
  open,
  movable,
  onOpen,
}: {
  b: BoardItem;
  showApp: boolean;
  open: boolean;
  movable: boolean;
  onOpen: () => void;
}) {
  const { attributes, listeners, setNodeRef, isDragging } = useDraggable({ id: idOf(b), disabled: !movable });
  const st = itemState(b.item);
  const cls = ["b-card", open && "is-open", isDragging && "is-dragging", !movable && "is-fixed"].filter(Boolean).join(" ");
  // Enter opens the update; Space picks the card up, the arrows carry it, Space drops it.
  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    if (e.key === "Enter") {
      e.preventDefault();
      onOpen();
      return;
    }
    listeners?.onKeyDown?.(e);
  };
  return (
    <li className="b-slot">
      <div
        ref={setNodeRef}
        {...attributes}
        {...listeners}
        onKeyDown={onKeyDown}
        onClick={onOpen}
        className={cls}
        aria-current={open || undefined}
        aria-roledescription={movable ? "card you can move" : "card"}
        aria-disabled={undefined}
        aria-label={`${b.item.lead.name} ${changeText(b.item.lead)}: ${st.label}${showApp ? `, in ${b.app.workspace.repo}` : ""}`}
      >
        <CardBody b={b} showApp={showApp} />
      </div>
    </li>
  );
}

function ColumnView({
  col,
  items,
  dragging,
  showApp,
  openId,
  onOpen,
}: {
  col: BoardColumn;
  items: BoardItem[];
  dragging: BoardItem | undefined;
  showApp: boolean;
  openId: number;
  onOpen: (b: BoardItem) => void;
}) {
  const drops = dragging ? dropsFor(dragging) : undefined;
  const takes = !drops || drops.has(col.key);
  const { setNodeRef, isOver } = useDroppable({ id: col.key, disabled: !takes });
  const [all, setAll] = useState(false);
  const limit = col.closed ? closedShown : openShown;
  const shown = all ? items : items.slice(0, limit);
  const cls = [
    "b-col",
    col.closed && "b-col-closed",
    dragging && (takes ? "is-target" : "is-not-target"),
    dragging && isOver && takes && "is-over",
  ]
    .filter(Boolean)
    .join(" ");
  return (
    <section ref={setNodeRef} className={cls} aria-labelledby={`col-${col.key}`}>
      <header className="b-col-head">
        <h2 id={`col-${col.key}`}>{col.label}</h2>
        <span className="b-count">{items.length}</span>
      </header>
      {items.length === 0 && <p className="b-hint">{col.hint}</p>}
      <ol className="b-cards">
        {shown.map((b) => (
          <BoardCard
            key={b.item.key + b.card.id}
            b={b}
            showApp={showApp}
            open={[b.item.lead, ...b.item.more].some((x) => x.card.id === openId)}
            movable={dropsFor(b).size > 0}
            onOpen={() => onOpen(b)}
          />
        ))}
      </ol>
      {items.length > shown.length && (
        <button type="button" className="btn-link b-fold" onClick={() => setAll(true)}>
          Show all {items.length}
        </button>
      )}
      {all && items.length > limit && (
        <button type="button" className="btn-link b-fold" onClick={() => setAll(false)}>
          Show fewer
        </button>
      )}
    </section>
  );
}

/**
 * Updates as a board: a column for each stage of an update's life. Drag a
 * card to another column, or pick it up with Space and carry it with the
 * arrow keys: to Updating starts it, to Skipped skips it, to Done marks it
 * done. Columns that would not take the card fade while it moves.
 */
export function UpdateBoard({
  groups,
  showApp,
  openId,
  onOpen,
  onDrop,
}: {
  groups: AppUpdates[];
  showApp: boolean;
  openId: number;
  onOpen: (b: BoardItem) => void;
  onDrop: (b: BoardItem, to: Column, drop: Drop) => void;
}) {
  const columns = useMemo(() => boardItems(groups), [groups]);
  const byId = useMemo(() => {
    const m = new Map<string, BoardItem>();
    for (const list of columns.values()) for (const b of list) m.set(idOf(b), b);
    return m;
  }, [columns]);
  const [activeId, setActiveId] = useState<string | null>(null);
  const dragging = activeId ? byId.get(activeId) : undefined;
  const sensors = useSensors(
    useSensor(PointerSensor, { activationConstraint: { distance: 6 } }),
    useSensor(KeyboardSensor, {
      coordinateGetter: columnCoordinates,
      keyboardCodes: { start: ["Space"], cancel: ["Escape"], end: ["Space", "Enter"] },
    }),
  );

  const nameOf = (id: string | number) => byId.get(String(id))?.item.lead.name ?? "the update";
  const announcements: Announcements = {
    onDragStart: ({ active }) =>
      `Picked up ${nameOf(active.id)}. The left and right arrow keys choose a column, space drops it, escape puts it back.`,
    onDragOver: ({ active, over }) =>
      over ? `${nameOf(active.id)} is over ${columnLabel(over.id as Column)}.` : `${nameOf(active.id)} is not over a column that takes it.`,
    onDragEnd: ({ active, over }) =>
      over ? `Dropped ${nameOf(active.id)} in ${columnLabel(over.id as Column)}.` : `${nameOf(active.id)} did not move.`,
    onDragCancel: ({ active }) => `Cancelled. ${nameOf(active.id)} did not move.`,
  };

  return (
    <DndContext
      sensors={sensors}
      collisionDetection={rectIntersection}
      accessibility={{
        announcements,
        screenReaderInstructions: {
          draggable: "Press enter to open this update. To move it, press space, then the left and right arrow keys, and space to drop it.",
        },
      }}
      onDragStart={({ active }) => setActiveId(String(active.id))}
      onDragCancel={() => setActiveId(null)}
      onDragEnd={({ active, over }) => {
        setActiveId(null);
        const b = byId.get(String(active.id));
        const to = over?.id as Column | undefined;
        const drop = b && to ? dropsFor(b).get(to) : undefined;
        if (b && to && drop) onDrop(b, to, drop);
      }}
    >
      <div className={dragging ? "board is-dragging" : "board"}>
        {boardColumns.map((col) => (
          <ColumnView
            key={col.key}
            col={col}
            items={columns.get(col.key) ?? []}
            dragging={dragging}
            showApp={showApp}
            openId={openId}
            onOpen={onOpen}
          />
        ))}
      </div>
      <DragOverlay dropAnimation={null}>
        {dragging ? (
          <div className="b-card b-card-overlay">
            <CardBody b={dragging} showApp={showApp} />
          </div>
        ) : null}
      </DragOverlay>
    </DndContext>
  );
}

/** The board's frame while it loads: the same columns, so nothing moves when the cards arrive. */
export function BoardSkeleton() {
  return (
    <div className="board" aria-busy="true">
      <span className="visually-hidden">Loading the board</span>
      {boardColumns.map((c) => (
        <section key={c.key} className={c.closed ? "b-col b-col-closed" : "b-col"} aria-hidden="true">
          <header className="b-col-head">
            <h2>{c.label}</h2>
          </header>
          <span className="b-card-skeleton" />
          <span className="b-card-skeleton" />
        </section>
      ))}
    </div>
  );
}
