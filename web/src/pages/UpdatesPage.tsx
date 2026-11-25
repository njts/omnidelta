import { useMemo, useState } from "react";
import { Link, useSearchParams } from "react-router";
import type { AppUpdates, Update } from "../api/api.gen";
import type { Column } from "../api/model.gen";
import { useBoardUpdates, useMeta, useUpdates, type CardAction } from "../api/queries";
import { BoardSkeleton, UpdateBoard } from "../components/board/UpdateBoard";
import { EmptyState, ErrorState } from "../components/States";
import { Status } from "../components/Status";
import { Toast } from "../components/Toast";
import { findItem, useUpdateActions } from "../components/update/actions";
import { UpdateRow } from "../components/update/UpdateRow";
import { UpdateSheet } from "../components/update/UpdateSheet";
import { ViewSwitch } from "../components/ViewSwitch";
import type { BoardItem, Drop } from "../lib/board";
import { groupUpdates } from "../lib/updates";
import { useUpdatesView } from "../lib/view";

/** Placeholder rows that take the room the list will take. */
export function RowsSkeleton({ rows = 4 }: { rows?: number }) {
  return (
    <ul className="u-list" aria-hidden="true">
      {Array.from({ length: rows }, (_, i) => (
        <li key={i} className="u-row u-row-skeleton">
          <span className="skeleton-line" />
          <span className="skeleton-line skeleton-short" />
        </li>
      ))}
    </ul>
  );
}

const folded = 5;

/** One app's updates, one row per upgrade, under its name; past five, the rest wait behind a button. */
export function UpdateGroup({
  g,
  titled,
  busyCard,
  openId,
  onOpen,
  onAct,
}: {
  g: AppUpdates;
  titled: boolean;
  busyCard: number | undefined;
  openId?: number;
  onOpen: (u: Update) => void;
  onAct: (u: Update, action: CardAction) => void;
}) {
  const ws = g.workspace;
  const items = useMemo(() => groupUpdates(g.updates), [g.updates]);
  const [all, setAll] = useState(false);
  const shown = all ? items : items.slice(0, folded);
  const n = items.length;
  const byId = new Map(g.updates.map((u) => [u.card.id, u]));
  return (
    <section className="u-group" aria-label={`${ws.repo}: ${n} updates`}>
      {titled && (
        <header className="u-group-head">
          <h2>
            <Link to={`/apps/${ws.owner}/${ws.repo}`}>{ws.repo}</Link>
          </h2>
          <span className="u-count">{n === 1 ? "1 update" : `${n} updates`}</span>
          {g.working && <Status tone="working">Updating now</Status>}
          {ws.reportOnly && <span className="u-auto">Report only</span>}
          {!ws.reportOnly && ws.autoUpdate && <span className="u-auto">Updates itself</span>}
        </header>
      )}
      <ul className="u-list">
        {shown.map((it) => (
          <UpdateRow
            key={it.key}
            item={it}
            ws={ws}
            busy={[it.lead, ...it.more].some((x) => x.card.id === busyCard)}
            open={[it.lead, ...it.more].some((x) => x.card.id === openId)}
            onOpen={() => onOpen(it.lead)}
            onAct={(cardId, a) => onAct(byId.get(cardId) ?? it.lead, a)}
          />
        ))}
      </ul>
      {n > folded && (
        <button type="button" className="btn-link u-fold" onClick={() => setAll(!all)} aria-expanded={all}>
          {all ? "Show fewer" : `Show all ${n}`}
        </button>
      )}
    </section>
  );
}

/** What a drop on the board does, as the action the list's buttons take. */
const dropAction: Record<Drop, CardAction> = { update: "update", skip: "skip", done: "done", move: "move" };

/** Acts on a board drop: the change the card's status comes from moves, and its upgrade with it. */
export function boardDrop(run: (u: Update, action: CardAction, column?: Column) => void) {
  return (b: BoardItem, to: Column, drop: Drop) => {
    const u = [b.item.lead, ...b.item.more].find((x) => x.card.id === b.card.id) ?? b.item.lead;
    run(u, dropAction[drop], drop === "move" ? to : undefined);
  };
}

export function UpdatesPage() {
  const [view, setView] = useUpdatesView();
  const [params, setParams] = useSearchParams();
  const list = useUpdates();
  const board = useBoardUpdates(view === "board");
  const meta = useMeta();
  const { openId, open, close, run, busyCard, toast } = useUpdateActions();
  const verdicts = new Map((meta.data?.verdicts ?? []).map((v) => [v.key, v.label]));
  const query = view === "board" ? board : list;
  const data = query.data;
  const appFilter = params.get("app") ?? "";
  const shownGroups = (data?.apps ?? []).filter((g) => !appFilter || g.workspace.repo === appFilter);
  const open_ = data?.apps.reduce((n, g) => n + groupUpdates(g.updates).length, 0) ?? 0;
  const appsWithOpen = data?.apps.filter((g) => g.updates.length > 0).length ?? 0;
  const selected = findItem(data?.apps ?? [], openId);
  const setApp = (repo: string) =>
    setParams((p) => {
      if (repo) p.set("app", repo);
      else p.delete("app");
      return p;
    });

  const updatesText = (n: number) => (n === 1 ? "1 update" : `${n} updates`);
  let lead = "Everything your watched apps need, the most urgent first.";
  if (data && view === "board" && appFilter) {
    const g = shownGroups[0];
    lead = `${updatesText(g ? groupUpdates(g.updates).length : 0)} in ${appFilter}.`;
  } else if (data && open_ > 0) {
    lead = `${updatesText(open_)} in ${appsWithOpen === 1 ? "1 app" : `${appsWithOpen} apps`}.`;
    if (data.upToDate.length) lead += ` ${data.upToDate.length === 1 ? "1 app is" : `${data.upToDate.length} apps are`} up to date.`;
  }
  const boardView = view === "board" && data && data.watching > 0;

  return (
    <div className={view === "board" ? "page page-board" : "page page-narrow"}>
      <div className="page-head page-head-row">
        <div className="page-head">
          <h1>Updates</h1>
          <p className="lead">{lead}</p>
        </div>
        <div className="page-tools">
          {boardView && (data?.apps.length ?? 0) > 1 && (
            <label className="select">
              <span className="visually-hidden">Show the updates of</span>
              <select value={appFilter} onChange={(e) => setApp(e.target.value)}>
                <option value="">All apps</option>
                {data?.apps.map((g) => (
                  <option key={g.workspace.id} value={g.workspace.repo}>
                    {g.workspace.repo}
                  </option>
                ))}
              </select>
            </label>
          )}
          <ViewSwitch view={view} onChange={setView} />
        </div>
      </div>
      {query.isPending && (view === "board" ? <BoardSkeleton /> : <RowsSkeleton />)}
      {query.isError && <ErrorState title="The updates did not load" error={query.error} onRetry={() => void query.refetch()} />}
      {data && data.watching === 0 && (
        <EmptyState title="Choose the apps Omnidelta looks after">
          <p>Turn on Watch for an app and its updates show here.</p>
          <Link className="btn" to="/apps">
            Choose apps
          </Link>
        </EmptyState>
      )}
      {data && data.watching > 0 && open_ === 0 && view === "list" && (
        <EmptyState title={data.watching === 1 ? "Your watched app is up to date" : `All ${data.watching} watched apps are up to date`}>
          <p>Omnidelta checks every app's sources each hour.</p>
          <Link to="/activity">See what it did</Link>
        </EmptyState>
      )}
      {view === "list" &&
        data?.apps.map((g) => (
          <UpdateGroup key={g.workspace.id} g={g} titled busyCard={busyCard} openId={openId} onOpen={(u) => open(u.card.id)} onAct={run} />
        ))}
      {view === "list" && data && open_ > 0 && data.upToDate.length > 0 && (
        <p className="u-uptodate">Up to date: {data.upToDate.map((n) => n.split("/")[1]).join(", ")}.</p>
      )}
      {boardView && (
        <UpdateBoard
          groups={shownGroups}
          showApp={!appFilter && (data?.apps.length ?? 0) > 1}
          openId={openId}
          onOpen={(b) => open(b.card.id)}
          onDrop={boardDrop(run)}
        />
      )}
      {selected && (
        <UpdateSheet
          item={selected.item}
          ws={selected.g.workspace}
          deploy={selected.g.deploy}
          verdicts={verdicts}
          beside={view === "list"}
          busy={[selected.item.lead, ...selected.item.more].some((x) => x.card.id === busyCard)}
          onClose={close}
          onAct={(cardId, a) => run(selected.updates.get(cardId) ?? selected.item.lead, a)}
        />
      )}
      <Toast message={toast} />
    </div>
  );
}
