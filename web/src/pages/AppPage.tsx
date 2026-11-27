import { useRef, useState } from "react";
import type { AppUpdates } from "../api/api.gen";
import { Link, NavLink, useParams } from "react-router";
import {
  useActivity,
  useApp,
  useBoardUpdates,
  useChangeApp,
  useDeployApp,
  useFly,
  useFlyApps,
  useMeta,
  useStack,
  useUpdates,
} from "../api/queries";
import { DeployCell } from "../components/DeployCell";
import { StackFlow } from "../components/flow/StackFlow";
import { Flaps } from "../components/Flaps";
import { Monogram } from "../components/Monogram";
import { BoardSkeleton, UpdateBoard } from "../components/board/UpdateBoard";
import { EmptyState, ErrorState, Skeleton } from "../components/States";
import { Status } from "../components/Status";
import { Switch } from "../components/Switch";
import { Toast, type ToastMessage } from "../components/Toast";
import { findItem, useUpdateActions } from "../components/update/actions";
import { FocusList } from "../components/update/FocusList";
import { UpdateSheet } from "../components/update/UpdateSheet";
import { ViewSwitch } from "../components/ViewSwitch";
import { shortDay } from "../lib/format";
import { appSummary, triage } from "../lib/triage";
import { activityLink, activityText, updatesSummary } from "../lib/updates";
import { useUpdatesView } from "../lib/view";
import { ReportPage } from "./ReportPage";
import { StackPage } from "./StackPage";
import { boardAct, boardDrop } from "./UpdatesPage";

export type AppTab = "updates" | "flow" | "dependencies" | "report";

export function AppPage({ tab }: { tab: AppTab }) {
  const { owner = "", repo = "" } = useParams();
  const [view, setView] = useUpdatesView();
  const app = useApp(owner, repo);
  const board = view === "board" && tab === "updates";
  const updates = useUpdates();
  const actions = useUpdateActions();
  const wsId = app.data?.workspace?.id;
  const mine = (groups: AppUpdates[] | undefined) => (groups ?? []).filter((g) => g.workspace.id === wsId);
  // The list holds open updates only; an address naming a closed one looks it up among the board's.
  const listHit = board ? undefined : findItem(mine(updates.data?.apps), actions.openId);
  const boardUpdates = useBoardUpdates(board || tab === "flow" || (actions.openId > 0 && Boolean(updates.data) && !listHit));
  const stack = useStack(wsId ?? 0, tab === "flow");
  const flowGroup = boardUpdates.data?.apps.find((g) => g.workspace.id === wsId);
  const activity = useActivity();
  const fly = useFly();
  const meta = useMeta();
  const change = useChangeApp();
  const deploy = useDeployApp();
  const [toast, setToast] = useState<ToastMessage | null>(null);
  const toastId = useRef(0);
  const say = (text: string, tone: ToastMessage["tone"] = "info") => setToast({ id: ++toastId.current, text, tone });

  const a = app.data;
  const ws = a?.workspace;
  const watching = Boolean(ws?.watching);
  const flyReady = Boolean(fly.data?.ready);
  const flyApps = useFlyApps(flyReady && watching && !ws?.flyApp && !ws?.reportOnly);
  const source = board ? boardUpdates : updates;
  const group = source.data?.apps.find((g) => g.workspace.id === ws?.id);
  const history = (activity.data ?? []).filter((x) => x.workspaceId === ws?.id).slice(0, 8);
  const verdicts = new Map((meta.data?.verdicts ?? []).map((v) => [v.key, v.label]));
  const selected = listHit ?? findItem(mine(boardUpdates.data?.apps), actions.openId);
  const base = `/apps/${owner}/${repo}`;
  const openGroup = updates.data?.apps.find((g) => g.workspace.id === ws?.id);
  const summary =
    ws?.watching && !ws.reportOnly && updates.data
      ? updatesSummary(
          openGroup ? [openGroup] : [],
          (activity.data ?? []).filter((x) => x.workspaceId === ws.id),
        )
      : undefined;

  const t = triage(openGroup ? [openGroup] : []);

  const flip = (field: "watching" | "autoUpdate" | "flyApp", value: boolean | string) =>
    change.mutate(
      { owner, repo, change: { [field]: value } },
      { onError: (err) => say(`Could not change ${repo}: ${err.message}`, "error") },
    );
  const ship = (launch: boolean) =>
    deploy.mutate(
      { owner, repo, launch },
      {
        onSuccess: () => say(launch ? `Preparing ${repo} for Fly.io.` : `Deploying ${repo}.`),
        onError: (err) => say(`Could not deploy ${repo}: ${err.message}`, "error"),
      },
    );
  const saving = (field: string) => change.isPending && field in (change.variables?.change ?? {});
  const deploying = a?.deploy?.state === "running";

  return (
    <div className={board ? "page page-board" : "page page-narrow"}>
      <div className="page-head">
        <p className="crumb">
          <Link to="/apps">Apps</Link>
        </p>
        <div className="app-title">
          <Monogram name={repo} theirs={ws?.reportOnly} large />
          <h1>{repo}</h1>
        </div>
        <p className="meta">
          <a href={`https://github.com/${owner}/${repo}`}>
            github.com/{owner}/{repo}
          </a>
          {a && <span className="meta-sep">{appSummary(a, openGroup)}</span>}
        </p>
      </div>

      {summary && summary.open + summary.mergedWeek > 0 && (
        <div className="flap-strip" role="group" aria-label={`${repo} at a glance`}>
          <Flaps n={t.now} label="To do now" accent={t.now > 0} />
          <Flaps n={t.waiting - t.now} label="Can wait" />
          <Flaps n={summary.updating} label="Updating now" />
          <Flaps n={summary.mergedWeek} label="Merged this week" />
        </div>
      )}

      {app.isPending && <Skeleton lines={2} label="Loading the app" />}
      {app.isError && <ErrorState title="The app did not load" error={app.error} onRetry={() => void app.refetch()} />}

      {a && (
        <div className="app-controls">
          <div className="app-control">
            <div className="app-control-top">
              <span className="app-control-label">Watch</span>
              <Switch label={`Watch ${repo}`} checked={watching} saving={saving("watching")} onChange={(v) => flip("watching", v)} />
            </div>
            <p className="app-control-hint">Lists the updates that touch its code.</p>
          </div>
          {ws?.reportOnly ? (
            <div className="app-control app-control-wide">
              <div className="app-control-top">
                <span className="app-control-label">Report only</span>
              </div>
              <p className="app-control-hint">
                Not your repo: Omnidelta reads it and writes nothing to it, so no pull request, issue or comment, and no deploy.
              </p>
            </div>
          ) : (
            <>
              <div className="app-control">
                <div className="app-control-top">
                  <span className="app-control-label">Auto-update</span>
                  <Switch
                    label={`Auto-update ${repo}`}
                    checked={Boolean(ws?.autoUpdate)}
                    saving={saving("autoUpdate")}
                    disabledReason={!watching ? "Turn on Watch first" : ws?.reportOnly ? "Not your repo" : undefined}
                    onChange={(v) => flip("autoUpdate", v)}
                  />
                </div>
                <p className="app-control-hint">Merges an update once its tests pass, then deploys it.</p>
              </div>
              <div className="app-control">
                <div className="app-control-top">
                  <span className="app-control-label">Fly.io</span>
                  {ws?.flyApp && flyReady && !deploying && !ws.reportOnly && (
                    <button type="button" className="btn-link" onClick={() => ship(false)} disabled={deploy.isPending}>
                      Deploy now
                    </button>
                  )}
                </div>
                <div className="app-control-body">
                  {fly.data && <DeployCell app={a} fly={fly.data} busy={deploy.isPending} onDeploy={ship} />}
                  {flyApps.data && flyApps.data.length > 0 && (
                    <label className="fly-link">
                      <span>or link an app</span>
                      <select value="" onChange={(e) => e.target.value && flip("flyApp", e.target.value)}>
                        <option value="">Choose a Fly.io app</option>
                        {flyApps.data.map((f) => (
                          <option key={f.name} value={f.name}>
                            {f.name}
                          </option>
                        ))}
                      </select>
                    </label>
                  )}
                </div>
              </div>
            </>
          )}
        </div>
      )}

      {a && !watching && (
        <EmptyState title="Not watched">
          <p>
            Turn on Watch and Omnidelta reads this app's dependencies, finds their changelogs and advisories, and lists the updates that
            touch its code.
          </p>
        </EmptyState>
      )}

      {a && ws && watching && (
        <>
          <div className="tabs-row">
            <nav className="tabs" aria-label={`${repo} views`}>
              <NavLink to={base} end>
                Updates
              </NavLink>
              <NavLink to={`${base}/flow`}>Flow</NavLink>
              <NavLink to={`${base}/dependencies`}>Dependencies</NavLink>
              <NavLink to={`${base}/report`}>Report</NavLink>
            </nav>
            {tab === "updates" && <ViewSwitch view={view} onChange={setView} />}
          </div>

          {tab === "updates" && board && (
            <>
              {boardUpdates.isPending && <BoardSkeleton />}
              {boardUpdates.data && (
                <UpdateBoard
                  groups={group ? [group] : []}
                  lanes={false}
                  openId={actions.openId}
                  busyCard={actions.busyCard}
                  onOpen={(b) => actions.open(b.card.id)}
                  onDrop={boardDrop(actions.run)}
                  onAct={boardAct(actions.run)}
                />
              )}
            </>
          )}

          {tab === "updates" && !board && (
            <>
              {!group && updates.data && (
                <p className="empty">
                  {ws.confirmedAt ? "Up to date: nothing waits." : "Omnidelta is reading this app. Its updates show here."}
                </p>
              )}
              {group && (
                <FocusList
                  groups={[group]}
                  openId={actions.openId}
                  busyCard={actions.busyCard}
                  bulkBusy={actions.bulk}
                  onOpen={(b) => actions.open(b.item.lead.card.id)}
                  onAct={actions.run}
                  onActMany={(list, action) => void actions.runMany(list, action)}
                />
              )}
            </>
          )}
          {tab === "updates" && history.length > 0 && (
            <section className="history" aria-labelledby="history-title">
              <h2 id="history-title">History</h2>
              <ol className="act-list">
                {history.map((x, i) => {
                  const t = activityText(x);
                  const link = activityLink(x);
                  return (
                    <li key={i} className="act">
                      <time dateTime={x.at}>{shortDay(new Date(x.at))}</time>
                      <Status tone={t.tone}>{t.text}</Status>
                      {link && (
                        <a href={link.url} target="_blank" rel="noreferrer" className="act-link">
                          {link.label}
                        </a>
                      )}
                    </li>
                  );
                })}
              </ol>
            </section>
          )}
          {tab === "flow" && stack.data && <StackFlow stack={stack.data.items} group={flowGroup} onOpen={actions.open} />}
          {tab === "flow" && stack.isPending && <Skeleton lines={8} label="Reading the stack" />}
          {tab === "dependencies" && <StackPage workspaceId={ws.id} embedded />}
          {tab === "report" && <ReportPage workspaceId={ws.id} embedded />}
        </>
      )}

      {selected && ws && (
        <UpdateSheet
          item={selected.item}
          ws={ws}
          deploy={a?.deploy}
          verdicts={verdicts}
          beside={!board}
          busy={[selected.item.lead, ...selected.item.more].some((x) => x.card.id === actions.busyCard)}
          onClose={actions.close}
          onAct={(cardId, x) => actions.run(selected.updates.get(cardId) ?? selected.item.lead, x)}
        />
      )}
      <Toast message={actions.toast ?? toast} />
    </div>
  );
}
