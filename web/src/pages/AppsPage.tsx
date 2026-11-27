import { useMemo, useRef, useState } from "react";
import { Link } from "react-router";
import type { App } from "../api/api.gen";
import { useApps, useChangeApp, useDeployApp, useUpdates } from "../api/queries";
import { AddRepoDialog } from "../components/AddRepoDialog";
import { DeployCell } from "../components/DeployCell";
import { Fold } from "../components/Fold";
import { Monogram } from "../components/Monogram";
import { ErrorState } from "../components/States";
import { Switch } from "../components/Switch";
import { Toast, type ToastMessage } from "../components/Toast";
import { appSummary } from "../lib/triage";
import { RowsSkeleton } from "./UpdatesPage";

// How many unwatched repos show before the rest wait behind a button.
const few = 6;

/** Watched apps first, the ones with most to do on top; the rest as GitHub lists them. */
function ordered(apps: App[]): App[] {
  const watched = apps.filter((a) => a.workspace?.watching);
  const rest = apps.filter((a) => !a.workspace?.watching);
  watched.sort((a, b) => b.updates - a.updates || a.repo.name.localeCompare(b.repo.name));
  return [...watched, ...rest];
}

export function AppsPage() {
  const apps = useApps();
  const updates = useUpdates();
  const change = useChangeApp();
  const deploy = useDeployApp();
  const [query, setQuery] = useState("");
  const [allRest, setAllRest] = useState(false);
  const [toast, setToast] = useState<ToastMessage | null>(null);
  const toastId = useRef(0);
  const say = (text: string, tone: ToastMessage["tone"] = "info") => setToast({ id: ++toastId.current, text, tone });

  const data = apps.data;
  const rows = useMemo(() => {
    const all = ordered(data?.apps ?? []);
    const q = query.trim().toLowerCase();
    return all.filter((a) => a.workspace?.watching || !q || a.repo.name.toLowerCase().includes(q));
  }, [data, query]);

  const flip = (a: App, field: "watching" | "autoUpdate", value: boolean) =>
    change.mutate(
      { owner: a.repo.owner, repo: a.repo.name, change: { [field]: value } },
      {
        onError: (err) => say(`Could not change ${a.repo.name}: ${err.message}`, "error"),
        onSuccess: () => {
          if (field === "watching" && value && !a.workspace) say(`Watching ${a.repo.name}. Omnidelta is reading it now.`);
        },
      },
    );
  const ship = (a: App, launch: boolean) =>
    deploy.mutate(
      { owner: a.repo.owner, repo: a.repo.name, launch },
      {
        onSuccess: () => say(launch ? `Preparing ${a.repo.name} for Fly.io.` : `Deploying ${a.repo.name}.`),
        onError: (err) => say(`Could not deploy ${a.repo.name}: ${err.message}`, "error"),
      },
    );
  const saving = (a: App, field: "watching" | "autoUpdate") =>
    change.isPending && change.variables?.repo === a.repo.name && field in (change.variables?.change ?? {});

  const lineOf = (a: App) => appSummary(a, updates.data?.apps.find((x) => x.workspace.id === a.workspace?.id));
  const watchedRows = rows.filter((a) => a.workspace?.watching);
  const restRows = rows.filter((a) => !a.workspace?.watching);
  const restCount = data?.apps.filter((a) => !a.workspace?.watching).length ?? 0;

  return (
    <div className="page page-narrow">
      <div className="page-head page-head-row">
        <div className="page-head">
          <h1>Apps</h1>
          <p className="lead">Watch an app and Omnidelta looks after it. Auto-update lets it apply updates on its own.</p>
        </div>
        <AddRepoDialog label="Add someone else's repo" quiet />
      </div>

      {data && !data.fly.ready && (
        <p className="notice">
          To deploy apps to Fly.io, add a Fly.io token in <Link to="/settings">Settings</Link>.
        </p>
      )}
      {data?.problem && <p className="notice notice-error">{data.problem}</p>}

      {apps.isPending && <RowsSkeleton rows={6} />}
      {apps.isError && <ErrorState title="Your apps did not load" error={apps.error} onRetry={() => void apps.refetch()} />}
      {data && watchedRows.length > 0 && (
        <section className="apps-section" aria-labelledby="apps-watched">
          <h2 id="apps-watched" className="visually-hidden">
            Watched
          </h2>
          <ul className="app-tiles">
            {watchedRows.map((a) => {
              const ws = a.workspace;
              return (
                <li key={`${a.repo.owner}/${a.repo.name}`} className="app-tile">
                  <div className="app-tile-head">
                    <Monogram name={a.repo.name} theirs={ws?.reportOnly} large />
                    <div className="app-tile-title">
                      <Link className="app-name" to={`/apps/${a.repo.owner}/${a.repo.name}`}>
                        {a.repo.name}
                      </Link>
                      <span className="app-line">
                        {lineOf(a)}
                        {a.repo.private && <span className="app-tag">Private</span>}
                        {a.repo.fork && <span className="app-tag">Fork</span>}
                      </span>
                    </div>
                  </div>
                  <dl className="app-tile-controls">
                    <div>
                      <dt>Watch</dt>
                      <dd>
                        <Switch
                          label={`Watch ${a.repo.name}`}
                          checked
                          saving={saving(a, "watching")}
                          onChange={(v) => flip(a, "watching", v)}
                        />
                      </dd>
                    </div>
                    <div>
                      <dt>Auto-update</dt>
                      <dd>
                        <Switch
                          label={`Auto-update ${a.repo.name}`}
                          checked={Boolean(ws?.autoUpdate)}
                          saving={saving(a, "autoUpdate")}
                          disabledReason={ws?.reportOnly ? "Not your repo" : undefined}
                          onChange={(v) => flip(a, "autoUpdate", v)}
                        />
                      </dd>
                    </div>
                    <div>
                      <dt>Fly.io</dt>
                      <dd>
                        <DeployCell app={a} fly={data.fly} busy={deploy.isPending} onDeploy={(launch) => ship(a, launch)} />
                      </dd>
                    </div>
                  </dl>
                </li>
              );
            })}
          </ul>
        </section>
      )}

      {data && (restCount > 0 || query) && (
        <Fold title={watchedRows.length > 0 ? "Watch another app" : "Choose an app to watch"} count={restCount} open={watchedRows.length === 0}>
          <label className="search">
            <span className="visually-hidden">Find a repo</span>
            <input type="search" placeholder="Find a repo" value={query} onChange={(e) => setQuery(e.target.value)} />
          </label>
          {restRows.length === 0 && <p className="empty">No repo is named like “{query}”.</p>}
          <ul className="f-list">
            {(query || allRest ? restRows : restRows.slice(0, few)).map((a) => (
              <li key={`${a.repo.owner}/${a.repo.name}`} className="f-row apps-row">
                <span className="f-what">
                  <Link className="f-name" to={`/apps/${a.repo.owner}/${a.repo.name}`}>
                    {a.repo.name}
                  </Link>
                  {a.repo.private && <span className="app-tag">Private</span>}
                  {a.repo.fork && <span className="app-tag">Fork</span>}
                  {a.workspace?.flyApp && <span className="app-tag">Fly.io</span>}
                </span>
                <Switch
                  label={`Watch ${a.repo.name}`}
                  checked={false}
                  saving={saving(a, "watching")}
                  onChange={(v) => flip(a, "watching", v)}
                />
              </li>
            ))}
          </ul>
          {!query && restRows.length > few && (
            <button type="button" className="btn-link f-more" onClick={() => setAllRest(!allRest)} aria-expanded={allRest}>
              {allRest ? "Show fewer" : `Show all ${restRows.length}`}
            </button>
          )}
        </Fold>
      )}

      {data && data.others.length > 0 && (
        <Fold title="Other people's repos" count={data.others.length} hint="Read only: Omnidelta never writes to them. Each has a report.">
          <ul className="f-list">
            {data.others.map((a) => (
              <li key={`${a.repo.owner}/${a.repo.name}`} className="f-row apps-row">
                <span className="f-open">
                  <span className="f-what">
                    <Monogram name={a.repo.name} theirs />
                    <Link className="f-name" to={`/apps/${a.repo.owner}/${a.repo.name}`}>
                      {a.repo.owner}/{a.repo.name}
                    </Link>
                  </span>
                  <span className="f-title">{a.updates === 1 ? "1 update found" : `${a.updates} updates found`}</span>
                </span>
                <Link className="btn-quiet btn-small" to={`/apps/${a.repo.owner}/${a.repo.name}/report`}>
                  Report
                </Link>
              </li>
            ))}
          </ul>
        </Fold>
      )}
      <Toast message={toast} />
    </div>
  );
}
