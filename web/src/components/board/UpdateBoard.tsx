import { useMemo, useState, type KeyboardEvent, type MouseEvent, type PointerEvent } from "react";
import { Link } from "react-router";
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
import type { CardAction } from "../../api/queries";
import { boardColumns, boardItems, columnLabel, dropsFor, type BoardColumn, type BoardItem, type Drop } from "../../lib/board";
import { percent } from "../../lib/format";
import { changeText, itemState, shortTitle } from "../../lib/updates";
import { Monogram } from "../Monogram";
import { KindIcon } from "../KindIcon";
import { Status } from "../Status";
import { InlineCode } from "../update/Evidence";
import { columnCoordinates } from "./keyboard";

// A cell shows the first few cards; the rest wait behind a button. Done and Skipped show fewer.
const openShown = 8;
const closedShown = 4;

const idOf = (b: BoardItem) => String(b.card.id);
const cellId = (appId: number, col: Column) => `${appId}:${col}`;
const parseCell = (id: string): { appId: number; col: Column } => {
  const [app, col] = id.split(":");
  return { appId: Number(app), col: col as Column };
};

// Keep a press on a card's own button or link from starting a drag.
const stop = (e: PointerEvent) => e.stopPropagation();

/** The one thing a card offers, as in the list: update it, try it again, or open its pull request. */
function CardAction({ b, busy, onAct }: { b: BoardItem; busy: boolean; onAct: (b: BoardItem, a: CardAction) => void }) {
  const st = itemState(b.item);
  const w = st.card.work;
  if (w?.prUrl && w.prNumber) {
    return (
      <a
        className="b-act b-act-link"
        href={w.prUrl}
        target="_blank"
        rel="noreferrer"
        onPointerDown={stop}
        aria-label={`Pull request ${w.prNumber}`}
        title={`Pull request #${w.prNumber}`}
      >
        #{w.prNumber}
      </a>
    );
  }
  if (b.app.workspace.reportOnly || (st.action !== "update" && st.action !== "retry")) return null;
  const action: CardAction = st.action === "retry" ? "retry" : "update";
  return (
    <button type="button" className="b-act" onPointerDown={stop} onClick={() => onAct(b, action)} disabled={busy}>
      {action === "retry" ? "Try again" : "Update"}
    </button>
  );
}

/** What a card says first: the upgrade, and the change in a line or two. */
function CardBody({ b }: { b: BoardItem }) {
  const u = b.item.lead;
  const change = changeText(u);
  const n = b.item.more.length + 1;
  return (
    <>
      <span className="b-what">
        <KindIcon kind={u.card.kind} />
        <span className="b-name">{u.name}</span>
        {change && <span className="u-change">{change}</span>}
      </span>
      <span className="b-title">
        {n > 1 && <span className="u-more">{n} changes. </span>}
        <InlineCode text={shortTitle(u.card.title, u.name)} />
      </span>
    </>
  );
}

/** Where it stands, in a word, and what a running update is doing. */
function CardState({ b }: { b: BoardItem }) {
  const st = itemState(b.item);
  // How sure Jev was matters where an update waits for you; elsewhere the word says enough.
  const sure = st.card.column === "needs_you" && !st.card.work ? ` (${percent(st.card.confidence)})` : "";
  return (
    <>
      <Status tone={st.tone}>
        {st.label}
        {sure}
      </Status>
      {st.step && <span className="b-step">{st.step}</span>}
    </>
  );
}

function BoardCard({
  b,
  open,
  movable,
  busy,
  onOpen,
  onAct,
}: {
  b: BoardItem;
  open: boolean;
  movable: boolean;
  busy: boolean;
  onOpen: () => void;
  onAct: (b: BoardItem, a: CardAction) => void;
}) {
  const { attributes, listeners, setNodeRef, setActivatorNodeRef, isDragging } = useDraggable({ id: idOf(b), disabled: !movable });
  const st = itemState(b.item);
  const cls = ["b-card", open && "is-open", isDragging && "is-dragging", !movable && "is-fixed"].filter(Boolean).join(" ");
  // Enter opens the update; Space picks the card up, the arrows carry it, Space drops it.
  // Keys pressed on the card's own button or link are theirs.
  const onKeyDown = (e: KeyboardEvent<HTMLElement>) => {
    const onCard = (e.target as HTMLElement).classList.contains("b-open");
    if (!onCard) return;
    if (e.key === "Enter") {
      e.preventDefault();
      onOpen();
      return;
    }
    listeners?.onKeyDown?.(e);
  };
  // A click anywhere on the card opens it, except on its button or link.
  const onClick = (e: MouseEvent<HTMLElement>) => {
    if (!(e.target as HTMLElement).closest(".b-act")) onOpen();
  };
  return (
    <li className="b-slot">
      <article ref={setNodeRef} {...listeners} onKeyDown={onKeyDown} onClick={onClick} className={cls} data-tone={st.tone}>
        <div
          ref={setActivatorNodeRef}
          {...attributes}
          role="button"
          tabIndex={0}
          className="b-open"
          aria-current={open || undefined}
          aria-roledescription={movable ? "card you can move" : "card"}
          aria-disabled={undefined}
          aria-label={`${b.item.lead.name} ${changeText(b.item.lead)}: ${st.label}`}
        >
          <CardBody b={b} />
        </div>
        <div className="b-foot">
          <CardState b={b} />
          <CardAction b={b} busy={busy} onAct={onAct} />
        </div>
      </article>
    </li>
  );
}

/** One app's cards in one column: a well that takes the cards it may. */
function Cell({
  appId,
  col,
  items,
  dragging,
  openId,
  busyCard,
  onOpen,
  onAct,
}: {
  appId: number;
  col: BoardColumn;
  items: BoardItem[];
  dragging: BoardItem | undefined;
  openId: number;
  busyCard: number | undefined;
  onOpen: (b: BoardItem) => void;
  onAct: (b: BoardItem, a: CardAction) => void;
}) {
  // Only the dragged card's own app takes it, in the columns its state allows.
  const takes = !dragging || (dragging.app.workspace.id === appId && dropsFor(dragging).has(col.key));
  const { setNodeRef, isOver } = useDroppable({ id: cellId(appId, col.key), disabled: !takes });
  const [all, setAll] = useState(false);
  const limit = col.closed ? closedShown : openShown;
  const shown = all ? items : items.slice(0, limit);
  const cls = [
    "b-cell",
    col.closed && "b-cell-closed",
    dragging && (takes ? "is-target" : "is-not-target"),
    dragging && isOver && takes && "is-over",
  ]
    .filter(Boolean)
    .join(" ");
  return (
    <div ref={setNodeRef} className={cls} role="group" aria-label={col.label}>
      {shown.length > 0 && (
        <ol className="b-cards">
          {shown.map((b) => (
            <BoardCard
              key={b.item.key + b.card.id}
              b={b}
              open={[b.item.lead, ...b.item.more].some((x) => x.card.id === openId)}
              movable={dropsFor(b).size > 0}
              busy={[b.item.lead, ...b.item.more].some((x) => x.card.id === busyCard)}
              onOpen={() => onOpen(b)}
              onAct={onAct}
            />
          ))}
        </ol>
      )}
      {items.length > limit && (
        <button type="button" className="btn-link b-fold" onClick={() => setAll(!all)} aria-expanded={all}>
          {all ? "Show fewer" : `Show ${items.length - limit} more`}
        </button>
      )}
    </div>
  );
}

function Chevron() {
  return (
    <svg className="b-chevron" viewBox="0 0 12 12" aria-hidden="true">
      <path d="M 2 4 L 6 8 L 10 4" />
    </svg>
  );
}

/** The column headings: their own row, which stays at the top of the window while the lanes scroll under it. */
function Heads({ totals }: { totals?: (col: Column) => number }) {
  return (
    <div className="b-heads">
      {boardColumns.map((col) => (
        <div key={col.key} className="b-head" title={col.hint}>
          <h2>{col.label}</h2>
          {totals && <span className="b-count">{totals(col.key)}</span>}
        </div>
      ))}
    </div>
  );
}

/**
 * Updates as a board: a column for each stage of an update's life and,
 * when several apps show, a lane for each app, so an app's cards stay
 * together. Drag a card to another column of its lane, or pick it up with
 * Space and carry it with the arrow keys: to Updating starts it, to
 * Skipped skips it, to Done marks it done. What would not take the card
 * fades while it moves.
 */
export function UpdateBoard({
  groups,
  lanes,
  openId,
  busyCard,
  onOpen,
  onDrop,
  onAct,
}: {
  groups: AppUpdates[];
  lanes: boolean;
  openId: number;
  busyCard: number | undefined;
  onOpen: (b: BoardItem) => void;
  onDrop: (b: BoardItem, to: Column, drop: Drop) => void;
  onAct: (b: BoardItem, a: CardAction) => void;
}) {
  const perApp = useMemo(() => groups.map((g) => ({ g, columns: boardItems([g]) })), [groups]);
  const byId = useMemo(() => {
    const m = new Map<string, BoardItem>();
    for (const { columns } of perApp) for (const list of columns.values()) for (const b of list) m.set(idOf(b), b);
    return m;
  }, [perApp]);
  // Repos of others, watched in report-only mode, start folded: nothing on them is yours to move.
  const [folded, setFolded] = useState<Set<number>>(() => new Set(groups.filter((g) => g.workspace.reportOnly).map((g) => g.workspace.id)));
  const toggle = (id: number) =>
    setFolded((f) => {
      const next = new Set(f);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  const shown = (id: number) => !lanes || !folded.has(id);
  // The headings count what the open lanes show; a folded lane says its own count.
  const totals = (col: Column) =>
    perApp.reduce((n, { g, columns }) => n + (shown(g.workspace.id) ? (columns.get(col)?.length ?? 0) : 0), 0);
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
  const where = (id: string | number) => columnLabel(parseCell(String(id)).col);
  const announcements: Announcements = {
    onDragStart: ({ active }) =>
      `Picked up ${nameOf(active.id)}. The left and right arrow keys choose a column, space drops it, escape puts it back.`,
    onDragOver: ({ active, over }) =>
      over ? `${nameOf(active.id)} is over ${where(over.id)}.` : `${nameOf(active.id)} is not over a column that takes it.`,
    onDragEnd: ({ active, over }) => (over ? `Dropped ${nameOf(active.id)} in ${where(over.id)}.` : `${nameOf(active.id)} did not move.`),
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
        if (!b || !over) return;
        const { appId, col } = parseCell(String(over.id));
        const drop = appId === b.app.workspace.id ? dropsFor(b).get(col) : undefined;
        if (drop) onDrop(b, col, drop);
      }}
    >
      <div className={dragging ? "board is-dragging" : "board"}>
        <Heads totals={totals} />
        {perApp.map(({ g, columns }) => {
          const ws = g.workspace;
          const open = shown(ws.id);
          const n = boardColumns.reduce((k, c) => k + (c.closed ? 0 : (columns.get(c.key)?.length ?? 0)), 0);
          return (
            <section key={ws.id} className={lanes ? "b-lane" : "b-lane b-lane-only"} aria-label={ws.repo}>
              {lanes && (
                <header className="b-lane-head">
                  <button
                    type="button"
                    className="b-lane-toggle"
                    onClick={() => toggle(ws.id)}
                    aria-expanded={open}
                    aria-label={`${open ? "Fold" : "Unfold"} ${ws.repo}`}
                  >
                    <Chevron />
                  </button>
                  <Monogram name={ws.repo} theirs={ws.reportOnly} />
                  <h3>
                    <Link to={`/apps/${ws.owner}/${ws.repo}`}>{ws.repo}</Link>
                  </h3>
                  <span className="u-count">{n === 1 ? "1 open update" : `${n} open updates`}</span>
                  {g.working && <Status tone="working">Updating now</Status>}
                  <span className="u-auto">
                    {ws.reportOnly ? "Report only" : ws.autoUpdate ? "Updates itself" : "Drafts for your review"}
                  </span>
                </header>
              )}
              {open && (
                <div className="b-row">
                  {boardColumns.map((col) => (
                    <Cell
                      key={col.key}
                      appId={ws.id}
                      col={col}
                      items={columns.get(col.key) ?? []}
                      dragging={dragging}
                      openId={openId}
                      busyCard={busyCard}
                      onOpen={onOpen}
                      onAct={onAct}
                    />
                  ))}
                </div>
              )}
            </section>
          );
        })}
      </div>
      <DragOverlay dropAnimation={null}>
        {dragging ? (
          <article className="b-card b-card-overlay" data-tone={itemState(dragging.item).tone}>
            <div className="b-open">
              <CardBody b={dragging} />
            </div>
            <div className="b-foot">
              <CardState b={dragging} />
            </div>
          </article>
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
      <Heads />
      <section className="b-lane b-lane-only" aria-hidden="true">
        <div className="b-row">
          {boardColumns.map((c) => (
            <div key={c.key} className="b-cell">
              <span className="b-card-skeleton" />
            </div>
          ))}
        </div>
      </section>
    </div>
  );
}
