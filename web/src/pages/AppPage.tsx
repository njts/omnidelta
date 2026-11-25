import { useRef, useState } from "react";
import { Link, NavLink, useParams } from "react-router";
import { useActivity, useApp, useChangeApp, useDeployApp, useFly, useFlyApps, useMeta, useUpdates } from "../api/queries";
import { DeployCell } from "../components/DeployCell";
import { EmptyState, ErrorState, Skeleton } from "../components/States";
import { Status } from "../components/Status";
import { Switch } from "../components/Switch";
import { Toast, type ToastMessage } from "../components/Toast";
import { UpdateSheet } from "../components/update/UpdateSheet";
import { activityText, appLine } from "../lib/updates";
import { ReportPage } from "./ReportPage";
import { StackPage } from "./StackPage";
import { findItem, UpdateGroup, useUpdateActions } from "./UpdatesPage";

export type AppTab = "updates" | "dependencies" | "report";

export function AppPage({ tab }: { tab: AppTab }) {
  const { owner = "", repo = "" } = useParams();
  const app = useApp(owner, repo);
  const updates = useUpdates();
  const activity = useActivity();
  const fly = useFly();
  const meta = useMeta();
  const change = useChangeApp();
  const deploy = useDeployApp();
  const actions = useUpdateActions();
  const [toast, setToast] = useState<ToastMessage | null>(null);
  const toastId = useRef(0);
  const say = (text: string, tone: ToastMessage["tone"] = "info") => setToast({ id: ++toastId.current, text, tone });

  const a = app.data;
  const ws = a?.workspace;
  const watching = Boolean(ws?.watching);
  const flyReady = Boolean(fly.data?.ready);
  const flyApps = useFlyApps(flyReady && watching && !ws?.flyApp && !ws?.reportOnly);
  const group = updates.data?.apps.find((g) => g.workspace.id === ws?.id);
  const history = (activity.data ?? []).filter((x) => x.workspaceId === ws?.id).slice(0, 8);
  const verdicts = new Map((meta.data?.verdicts ?? []).map((v) => [v.key, v.label]));
  const selected = group ? findItem([group], actions.openId) : undefined;
  const base = `/apps/${owner}/${repo}`;

  const flip = (field: "watching" | "autoUpdate" | "flyApp", value: boolean | string) =>
    change.mutate({ owner, repo, change: { [field]: value } }, { onError: (err) => say(`Could not change ${repo}: ${err.message}`, "error") });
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
    <div className="page page-narrow">
      <div className="page-head">
        <p className="crumb">
          <Link to="/apps">Apps</Link>
        </p>
        <h1>{repo}</h1>
        <p className="meta">
          <a href={`https://github.com/${owner}/${repo}`}>
            github.com/{owner}/{repo}
          </a>
          {a && <span className="meta-sep">{appLine(a)}</span>}
        </p>
      </div>

      {app.isPending && <Skeleton lines={2} label="Loading the app" />}
      {app.isError && <ErrorState title="The app did not load" error={app.error} onRetry={() => void app.refetch()} />}

      {a && (
        <div className="app-controls">
          <div className="app-control">
            <span className="app-control-label">Watch</span>
            <Switch label={`Watch ${repo}`} checked={watching} saving={saving("watching")} onChange={(v) => flip("watching", v)} />
          </div>
          <div className="app-control">
            <span className="app-control-label">Auto-update</span>
            <Switch
              label={`Auto-update ${repo}`}
              checked={Boolean(ws?.autoUpdate)}
              saving={saving("autoUpdate")}
              disabledReason={!watching ? "Turn on Watch first" : ws?.reportOnly ? "Not your repo" : undefined}
              onChange={(v) => flip("autoUpdate", v)}
            />
          </div>
          <div className="app-control app-control-wide">
            <span className="app-control-label">Fly.io</span>
            {fly.data && <DeployCell app={a} fly={fly.data} busy={deploy.isPending} onDeploy={ship} />}
            {ws?.flyApp && flyReady && !deploying && !ws.reportOnly && (
              <button type="button" className="btn-link" onClick={() => ship(false)} disabled={deploy.isPending}>
                Deploy now
              </button>
            )}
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
      )}

      {a && !watching && (
        <EmptyState title="Not watched">
          <p>Turn on Watch and Omnidelta reads this app's dependencies, finds their changelogs and advisories, and lists the updates that touch its code.</p>
        </EmptyState>
      )}

      {a && ws && watching && (
        <>
          <nav className="tabs" aria-label={`${repo} views`}>
            <NavLink to={base} end>
              Updates
            </NavLink>
            <NavLink to={`${base}/dependencies`}>Dependencies</NavLink>
            <NavLink to={`${base}/report`}>Report</NavLink>
          </nav>

          {tab === "updates" && (
            <>
              {!group && updates.data && <p className="empty">{ws.confirmedAt ? "Up to date: nothing waits." : "Omnidelta is reading this app. Its updates show here."}</p>}
              {group && (
                <UpdateGroup g={group} titled={false} busyCard={actions.busyCard} openId={actions.openId} onOpen={actions.open} onAct={actions.run} />
              )}
              {history.length > 0 && (
                <section className="history" aria-labelledby="history-title">
                  <h2 id="history-title">History</h2>
                  <ol className="act-list">
                    {history.map((x, i) => {
                      const t = activityText(x);
                      return (
                        <li key={i} className="act">
                          <time dateTime={x.at}>{new Date(x.at).toLocaleDateString([], { day: "numeric", month: "short" })}</time>
                          <Status tone={t.tone}>{t.text}</Status>
                          {x.url && (
                            <a href={x.url} target="_blank" rel="noreferrer" className="act-link">
                              Open
                            </a>
                          )}
                        </li>
                      );
                    })}
                  </ol>
                </section>
              )}
            </>
          )}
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
          busy={[selected.item.lead, ...selected.item.more].some((x) => x.card.id === actions.busyCard)}
          onClose={actions.close}
          onAct={(cardId, x) => actions.run(selected.updates.get(cardId) ?? selected.item.lead, x)}
        />
      )}
      <Toast message={actions.toast ?? toast} />
    </div>
  );
}
