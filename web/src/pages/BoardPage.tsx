import { useMemo, useRef, useState } from "react";
import { Link, useParams } from "react-router";
import { ApiError } from "../api/client";
import type { Column } from "../api/model.gen";
import { useBoard, useFixCard, useMeta, useMoveCard } from "../api/queries";
import { Board, BoardSkeleton } from "../components/board/Board";
import { CardDetail } from "../components/board/CardDetail";
import type { Labels } from "../components/board/CardView";
import { EmptyState, ErrorState } from "../components/States";
import { Toast, type ToastMessage } from "../components/Toast";
import { WorkspaceHead } from "../components/WorkspaceHead";
import { findCard } from "../lib/board";
import { summary } from "../lib/summary";

const fallbackColumns = [
  { key: "new", label: "New" },
  { key: "needs_you", label: "Needs you" },
  { key: "do_it", label: "Do it" },
  { key: "in_review", label: "In review" },
  { key: "done", label: "Done" },
  { key: "dismissed", label: "Dismissed" },
];

export function BoardPage() {
  const id = Number(useParams().id);
  const board = useBoard(id);
  const meta = useMeta();
  const move = useMoveCard(id);
  const fixCard = useFixCard(id);
  const [toast, setToast] = useState<ToastMessage | null>(null);
  const [openId, setOpenId] = useState<number | null>(null);
  const toastId = useRef(0);
  const say = (text: string, tone: ToastMessage["tone"] = "info") => setToast({ id: ++toastId.current, text, tone });

  const labels: Labels = useMemo(
    () => ({
      kinds: new Map((meta.data?.kinds ?? []).map((k) => [k.key, k.label])),
      verdicts: new Map((meta.data?.verdicts ?? []).map((v) => [v.key, v.label])),
      columns: meta.data?.columns ?? fallbackColumns,
    }),
    [meta.data],
  );

  const onMove = (cardId: number, to: Column) => {
    const found = board.data ? findCard(board.data, cardId) : undefined;
    if (!found || found.column === to) return;
    const toLabel = labels.columns.find((c) => c.key === to)?.label ?? to;
    const fromLabel = labels.columns.find((c) => c.key === found.column)?.label ?? found.column;
    move.mutate(
      { cardId, column: to },
      {
        onSuccess: () => say(`Moved “${found.card.title}” to ${toLabel}.`),
        onError: (err) => say(`Could not move “${found.card.title}”: ${err.message} It is back in ${fromLabel}.`, "error"),
      },
    );
  };

  if (board.isError && board.error instanceof ApiError && board.error.status === 404) {
    return (
      <EmptyState title="No repo here">
        <p>
          Nothing is watched at this address. <Link to="/">Back to repos</Link>
        </p>
      </EmptyState>
    );
  }

  const ws = board.data?.workspace;
  // The open card is read from the live board, so it stays current.
  const open = openId !== null && board.data ? findCard(board.data, openId)?.card : undefined;
  const total = board.data?.columns.reduce((n, c) => n + c.cards.length, 0) ?? 0;
  return (
    <div className="page">
      <WorkspaceHead id={id} ws={ws} />
      <p className="lead">{board.data ? summary(board.data) : "\u00a0"}</p>
      {board.isPending && <BoardSkeleton columns={labels.columns} />}
      {board.isError && <ErrorState title="The board did not load" error={board.error} onRetry={() => void board.refetch()} />}
      {board.data && (
        <>
          <Board board={board.data} labels={labels} onMove={onMove} onOpen={(c) => setOpenId(c.id)} />
          {total === 0 &&
            (ws?.confirmedAt ? (
              <p className="empty">No cards yet. A card appears when a change in a watched source touches this code.</p>
            ) : (
              <p className="empty">
                No cards yet. Confirm what this repo depends on, and Omnidelta starts watching each item's sources.{" "}
                <Link to={`/w/${id}/stack`}>Review the stack</Link>
              </p>
            ))}
        </>
      )}
      {open && ws && (
        <CardDetail
          card={open}
          ws={ws}
          labels={labels}
          onClose={() => setOpenId(null)}
          onMove={(to) => onMove(open.id, to)}
          onRetry={() =>
            fixCard.mutate(open.id, {
              onSuccess: () => say(`Drafting the fix for “${open.title}” again.`),
              onError: (err) => say(`Could not start the fix: ${err.message}`, "error"),
            })
          }
        />
      )}
      <Toast message={toast} />
    </div>
  );
}
