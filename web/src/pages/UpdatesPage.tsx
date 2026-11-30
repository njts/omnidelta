import { useMemo } from "react";
import { Link, useSearchParams } from "react-router";
import type { Update } from "../api/api.gen";
import type { Column } from "../api/model.gen";
import { useActivity, useBoardUpdates, useMeta, useUpdates, type CardAction } from "../api/queries";
import { BoardSkeleton, UpdateBoard } from "../components/board/UpdateBoard";
import { Flaps } from "../components/Flaps";
import { EmptyState, ErrorState } from "../components/States";
import { Toast } from "../components/Toast";
import { findItem, useUpdateActions } from "../components/update/actions";
import { FocusList } from "../components/update/FocusList";
import { UpdateSheet } from "../components/update/UpdateSheet";
import { ViewSwitch } from "../components/ViewSwitch";
import type { BoardItem, Drop } from "../lib/board";
import { triage } from "../lib/triage";
import { groupUpdates, updatesSummary } from "../lib/updates";
import { useUpdatesView } from "../lib/view";
import { usePublicView } from "../lib/public";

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

/** What a drop on the board does, as the action the list's buttons take. */
const dropAction: Record<Drop, CardAction> = { update: "update", skip: "skip", done: "done", move: "move" };

// The change a card's status comes from: the one a move or an action applies to.
const stateUpdate = (b: BoardItem): Update => [b.item.lead, ...b.item.more].find((x) => x.card.id === b.card.id) ?? b.item.lead;

/** Acts on a board drop: the change the card's status comes from moves, and its upgrade with it. */
export function boardDrop(run: (u: Update, action: CardAction, column?: Column) => void) {
  return (b: BoardItem, to: Column, drop: Drop) => run(stateUpdate(b), dropAction[drop], drop === "move" ? to : undefined);
}

/** Acts on a card's own button, as the list's button does. */
export function boardAct(run: (u: Update, action: CardAction) => void) {
  return (b: BoardItem, action: CardAction) => run(stateUpdate(b), action);
}

export function UpdatesPage() {
  const [chosen, setView] = useUpdatesView();
  // The read-only copy shows the list: the board is for moving cards.
  const readOnly = usePublicView();
  const view = readOnly ? "list" : chosen;
  const [params, setParams] = useSearchParams();
  const list = useUpdates();
  const { openId, open, close, run, runMany, bulk, busyCard, toast } = useUpdateActions();
  // The list holds open updates only; an address naming a closed one looks it up among the board's.
  const listHit = view === "list" ? findItem(list.data?.apps ?? [], openId) : undefined;
  const board = useBoardUpdates(view === "board" || (openId > 0 && Boolean(list.data) && !listHit));
  const meta = useMeta();
  const activity = useActivity();
  const verdicts = new Map((meta.data?.verdicts ?? []).map((v) => [v.key, v.label]));
  const query = view === "board" ? board : list;
  const data = query.data;
  const appFilter = params.get("app") ?? "";
  const shownGroups = (data?.apps ?? []).filter((g) => !appFilter || g.workspace.repo === appFilter);
  const open_ = data?.apps.reduce((n, g) => n + groupUpdates(g.updates).length, 0) ?? 0;
  const appsWithOpen = data?.apps.filter((g) => g.updates.length > 0).length ?? 0;
  const selected = listHit ?? findItem(board.data?.apps ?? [], openId);
  const setApp = (repo: string) =>
    setParams((p) => {
      if (repo) p.set("app", repo);
      else p.delete("app");
      return p;
    });

  const summary = data && !appFilter ? updatesSummary(data.apps, activity.data ?? []) : undefined;
  const t = useMemo(() => triage(data?.apps ?? []), [data]);
  const updatesText = (n: number) => (n === 1 ? "1 update" : `${n} updates`);
  let lead = "Everything your watched apps need, the most urgent first.";
  if (data && view === "board" && appFilter) {
    const g = shownGroups[0];
    lead = `${updatesText(g ? groupUpdates(g.updates).length : 0)} in ${appFilter}.`;
  } else if (data && view === "board" && data.watching > 0 && open_ === 0) {
    lead = data.watching === 1 ? "Your watched app is up to date." : `All ${data.watching} watched apps are up to date.`;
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
          {summary && summary.open + summary.mergedWeek > 0 ? (
            <div className="flap-strip" role="group" aria-label="Your apps at a glance">
              <Flaps n={t.now} label="To do now" accent={t.now > 0} />
              <Flaps n={t.waiting - t.now} label="Can wait" />
              <Flaps n={summary.updating} label="Updating now" />
              <Flaps n={summary.mergedWeek} label="Merged this week" />
            </div>
          ) : (
            <p className="lead">{lead}</p>
          )}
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
          {!readOnly && <ViewSwitch view={view} onChange={setView} />}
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
      {view === "list" && data && open_ > 0 && (
        <FocusList
          groups={data.apps}
          openId={openId}
          busyCard={busyCard}
          bulkBusy={bulk}
          onOpen={(b) => open(b.item.lead.card.id)}
          onAct={run}
          onActMany={(list, action) => void runMany(list, action)}
        />
      )}
      {view === "list" && data && open_ > 0 && data.upToDate.length > 0 && (
        <p className="u-uptodate">Up to date: {data.upToDate.map((n) => n.split("/")[1]).join(", ")}.</p>
      )}
      {boardView && (
        <UpdateBoard
          groups={shownGroups}
          lanes={shownGroups.length > 1}
          openId={openId}
          busyCard={busyCard}
          onOpen={(b) => open(b.card.id)}
          onDrop={boardDrop(run)}
          onAct={boardAct(run)}
        />
      )}
      {selected && (
        <UpdateSheet
          item={selected.item}
          ws={selected.g.workspace}
          deploy={selected.g.deploy}
          verdicts={verdicts}
          beside={view === "list"}
          readOnly={readOnly}
          busy={[selected.item.lead, ...selected.item.more].some((x) => x.card.id === busyCard)}
          onClose={close}
          onAct={(cardId, a) => run(selected.updates.get(cardId) ?? selected.item.lead, a)}
        />
      )}
      <Toast message={toast} />
    </div>
  );
}
