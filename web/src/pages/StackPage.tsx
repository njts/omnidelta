import { useRef, useState, type ReactNode } from "react";
import { Link, useParams } from "react-router";
import type { Label } from "../api/api.gen";
import { ApiError } from "../api/client";
import type { ItemState, StackItem, Workspace } from "../api/model.gen";
import { useConfirmStack, useMapStack, useMeta, useRefreshSources, useSetItemState, useStack } from "../api/queries";
import { AddItemForm } from "../components/stack/AddItemForm";
import { ItemTable } from "../components/stack/ItemTable";
import { EmptyState, ErrorState } from "../components/States";
import { Toast, type ToastMessage } from "../components/Toast";
import { WorkspaceHead } from "../components/WorkspaceHead";
import { formatDate } from "../lib/format";
import { coverageCounts, groupItems, proposedCount, shortSha, watchedCount } from "../lib/stack";

const fallbackKinds: Label[] = [
  { key: "runtime", label: "Runtimes", one: "Runtime" },
  { key: "service", label: "Services", one: "Service" },
  { key: "platform", label: "Platforms", one: "Platform" },
  { key: "library", label: "Libraries", one: "Library" },
  { key: "image", label: "Container images", one: "Container image" },
  { key: "action", label: "CI actions", one: "CI action" },
];

/** Placeholder groups that take the space the stack will take. */
function StackSkeleton() {
  return (
    <div className="stack-skeleton" aria-hidden="true">
      {[3, 3, 5].map((rows, i) => (
        <div key={i} className="stack-group">
          <span className="skeleton-line skeleton-heading" />
          {Array.from({ length: rows }, (_, j) => (
            <span key={j} className="skeleton-line" />
          ))}
        </div>
      ))}
    </div>
  );
}

function Commit({ ws }: { ws: Workspace }) {
  if (!ws.commitSha) return <>the default branch</>;
  return (
    <>
      commit{" "}
      <a className="sha" href={`https://github.com/${ws.owner}/${ws.repo}/commit/${ws.commitSha}`}>
        {shortSha(ws.commitSha)}
      </a>
    </>
  );
}

/** Where the search for sources stands, in one sentence. */
function coverageSentence(items: StackItem[]): string {
  const c = coverageCounts(items);
  const parts: string[] = [];
  if (c.watched) parts.push(`official sources found for ${c.watched}`);
  if (c.looking) parts.push(`still looking for ${c.looking}`);
  if (c.missing) parts.push(`none found for ${c.missing}`);
  if (!parts.length) return "";
  const s = parts.join(", ");
  const byJev = items.some((it) => it.sources?.some((src) => src.decidedBy.startsWith("jev")));
  return ` ${s.charAt(0).toUpperCase()}${s.slice(1)}. The percentage beside a source is how sure ${byJev ? "Jev" : "the model"} is that it is official.`;
}

function Lead({
  ws,
  items,
  watched,
  proposed,
  onRefresh,
}: {
  ws: Workspace;
  items: StackItem[];
  watched: number;
  proposed: number;
  onRefresh: () => void;
}) {
  const things = watched === 1 ? "thing" : "things";
  if (!ws.confirmedAt) {
    return (
      <p className="lead">
        Omnidelta read <Commit ws={ws} /> and found {watched} {things} this code depends on. Remove what it should not watch, add
        what it missed, then confirm.
      </p>
    );
  }
  return (
    <p className="lead">
      Omnidelta watches {watched} {things} this code depends on, read from <Commit ws={ws} />
      {ws.mappedAt ? ` on ${formatDate(ws.mappedAt)}` : ""}.
      {proposed > 0 && ` ${proposed} ${proposed === 1 ? "is" : "are"} new since you confirmed.`}
      {coverageSentence(items)}{" "}
      <button type="button" className="link-button" onClick={onRefresh}>
        Look for sources again
      </button>
    </p>
  );
}

export function StackPage({ workspaceId, embedded }: { workspaceId?: number; embedded?: boolean } = {}) {
  const params = useParams();
  const id = workspaceId ?? Number(params.id);
  const stack = useStack(id);
  const meta = useMeta();
  const map = useMapStack(id);
  const confirm = useConfirmStack(id);
  const setItemState = useSetItemState(id);
  const refresh = useRefreshSources(id);
  const [toast, setToast] = useState<ToastMessage | null>(null);
  const toastId = useRef(0);
  const say = (text: string, tone: ToastMessage["tone"] = "info") => setToast({ id: ++toastId.current, text, tone });

  if (stack.isError && stack.error instanceof ApiError && stack.error.status === 404) {
    return (
      <EmptyState title="No repo here">
        <p>
          Nothing is watched at this address. <Link to="/">Back to repos</Link>
        </p>
      </EmptyState>
    );
  }

  const ws = stack.data?.workspace;
  const items = stack.data?.items ?? [];
  const kinds = meta.data?.itemKinds ?? fallbackKinds;
  const watched = watchedCount(items);
  const proposed = proposedCount(items);
  const mapped = ws?.mapState === "mapped" || items.length > 0;

  const readAgain = () =>
    map.mutate(undefined, { onError: (err) => say(`Could not start reading the repo: ${err.message}`, "error") });

  const onToggle = (it: StackItem) => {
    const removing = it.state !== "removed";
    const state: ItemState = removing ? "removed" : ws?.confirmedAt ? "confirmed" : "proposed";
    setItemState.mutate(
      { itemId: it.id, state },
      { onError: (err) => say(`Could not ${removing ? "remove" : "restore"} ${it.label}: ${err.message}`, "error") },
    );
  };

  const onConfirm = () =>
    confirm.mutate(undefined, {
      onSuccess: (s) => say(`Confirmed. Omnidelta watches ${watchedCount(s.items)} items in ${s.workspace.owner}/${s.workspace.repo}.`),
      onError: (err) => say(`Could not confirm the stack: ${err.message}`, "error"),
    });

  let action: ReactNode = null;
  if (ws?.mapState === "mapped") {
    if (!ws.confirmedAt || proposed > 0) {
      action = (
        <button type="button" className="btn" onClick={onConfirm} disabled={confirm.isPending}>
          {ws.confirmedAt ? `Confirm ${proposed} new` : `Confirm ${watched} items`}
        </button>
      );
    } else {
      action = (
        <button type="button" className="btn-quiet" onClick={readAgain} disabled={map.isPending}>
          Read the repo again
        </button>
      );
    }
  }

  return (
    <div className={embedded ? "embedded" : "page page-narrow"}>
      {embedded ? action && <div className="embedded-actions">{action}</div> : <WorkspaceHead id={id} ws={ws} action={action} />}
      {stack.isPending && <StackSkeleton />}
      {stack.isError && <ErrorState title="The stack did not load" error={stack.error} onRetry={() => void stack.refetch()} />}

      {ws?.mapState === "mapping" && (
        <div className="mapping" role="status">
          <p className="state-title">Reading {`${ws.owner}/${ws.repo}`}</p>
          <p>
            Omnidelta downloads the repo from GitHub and reads its manifests, lockfiles, Dockerfiles and workflows. Nothing in it is
            run.
          </p>
        </div>
      )}
      {ws?.mapState === "none" && (
        <EmptyState title="This repo has not been read yet">
          <p>Omnidelta reads the repo to list what the code depends on. Nothing in it is run.</p>
          <button type="button" className="btn" onClick={readAgain} disabled={map.isPending}>
            Read the repo
          </button>
        </EmptyState>
      )}
      {ws?.mapState === "failed" && (
        <ErrorState
          title="Omnidelta could not read this repo"
          error={new Error(ws.mapError || "The reason was not recorded.")}
          onRetry={readAgain}
        />
      )}
      {ws?.mapState === "mapping" && !mapped && <StackSkeleton />}

      {ws && mapped && (
        <>
          <Lead
            ws={ws}
            items={items}
            watched={watched}
            proposed={proposed}
            onRefresh={() =>
              refresh.mutate(undefined, {
                onSuccess: () => say("Looking for sources again. Each item updates as its sources are found."),
                onError: (err) => say(`Could not look for sources again: ${err.message}`, "error"),
              })
            }
          />
          <div className="stack">
            {groupItems(items, kinds).map((g) => (
              <ItemTable key={g.kind.key} group={g} ws={ws} onToggle={onToggle} />
            ))}
          </div>
          <AddItemForm workspaceId={id} kinds={kinds} onAdded={(it) => say(`Added ${it.label}. Omnidelta watches it from now on.`)} />
        </>
      )}
      <Toast message={toast} />
    </div>
  );
}
