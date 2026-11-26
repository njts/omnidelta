import { useMemo, useRef, useState } from "react";
import { Link } from "react-router";
import type { App } from "../api/api.gen";
import { useApps, useChangeApp, useDeployApp } from "../api/queries";
import { AddRepoDialog } from "../components/AddRepoDialog";
import { DeployCell } from "../components/DeployCell";
import { Monogram } from "../components/Monogram";
import { ErrorState } from "../components/States";
import { Switch } from "../components/Switch";
import { Toast, type ToastMessage } from "../components/Toast";
import { appLine } from "../lib/updates";
import { RowsSkeleton } from "./UpdatesPage";

type Show = "all" | "watched";

/** Watched apps first, the ones with most to do on top; the rest as GitHub lists them. */
function ordered(apps: App[]): App[] {
  const watched = apps.filter((a) => a.workspace?.watching);
  const rest = apps.filter((a) => !a.workspace?.watching);
  watched.sort((a, b) => b.updates - a.updates || a.repo.name.localeCompare(b.repo.name));
  return [...watched, ...rest];
}

export function AppsPage() {
  const apps = useApps();
  const change = useChangeApp();
  const deploy = useDeployApp();
  const [query, setQuery] = useState("");
  const [show, setShow] = useState<Show>("all");
  const [toast, setToast] = useState<ToastMessage | null>(null);
  const toastId = useRef(0);
  const say = (text: string, tone: ToastMessage["tone"] = "info") => setToast({ id: ++toastId.current, text, tone });

  const data = apps.data;
  const rows = useMemo(() => {
    const all = ordered(data?.apps ?? []);
    const q = query.trim().toLowerCase();
    return all.filter((a) => (show === "all" || a.workspace?.watching) && (!q || a.repo.name.toLowerCase().includes(q)));
  }, [data, query, show]);
  const watchedCount = data?.apps.filter((a) => a.workspace?.watching).length ?? 0;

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

  const watchedRows = rows.filter((a) => a.workspace?.watching);
  const restRows = rows.filter((a) => !a.workspace?.watching);

  return (
    <div className="page page-narrow">
      <div className="page-head page-head-row">
        <div className="page-head">
          <h1>Apps</h1>
          <p className="lead">Watch an app to see its updates. Auto-update applies them when the tests pass.</p>
        </div>
        <AddRepoDialog label="Add someone else's repo" quiet />
      </div>

      {data && !data.fly.ready && (
        <p className="notice">
          To deploy apps to Fly.io, add a Fly.io token in <Link to="/settings">Settings</Link>.
        </p>
      )}
      {data?.problem && <p className="notice notice-error">{data.problem}</p>}

      <div className="toolbar">
        <label className="search">
          <span className="visually-hidden">Find an app</span>
          <input type="search" placeholder="Find an app" value={query} onChange={(e) => setQuery(e.target.value)} />
        </label>
        <div className="segmented" role="group" aria-label="Show">
          <button type="button" aria-pressed={show === "all"} onClick={() => setShow("all")}>
            All <span className="seg-count">{data ? data.apps.length : ""}</span>
          </button>
          <button type="button" aria-pressed={show === "watched"} onClick={() => setShow("watched")}>
            Watched <span className="seg-count">{data ? watchedCount : ""}</span>
          </button>
        </div>
      </div>

      {apps.isPending && <RowsSkeleton rows={6} />}
      {apps.isError && <ErrorState title="Your apps did not load" error={apps.error} onRetry={() => void apps.refetch()} />}
      {data && rows.length === 0 && (
        <p className="empty">{query ? `No app is named like “${query}”.` : "No watched apps yet: turn on Watch for one."}</p>
      )}
      {data && watchedRows.length > 0 && (
        <section className="apps-section" aria-labelledby="apps-watched">
          <div className="apps-rest-head">
            <h2 id="apps-watched">Watched</h2>
            <span className="u-count">{watchedRows.length}</span>
          </div>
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
                        {appLine(a)}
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

      {data && show === "all" && restRows.length > 0 && (
        <section className="apps-section" aria-labelledby="apps-rest">
          <div className="apps-rest-head">
            <h2 id="apps-rest">Not watched</h2>
            <span className="u-count">{restRows.length}</span>
          </div>
          <ul className="apps-rest">
            {restRows.map((a) => (
              <li key={`${a.repo.owner}/${a.repo.name}`}>
                <span className="apps-rest-name">
                  <Link className="app-name" to={`/apps/${a.repo.owner}/${a.repo.name}`}>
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
        </section>
      )}

      {data && data.others.length > 0 && (
        <section className="others" aria-labelledby="others-title">
          <h2 id="others-title">Other people's repos</h2>
          <p className="lead-small">Read and judged in report-only mode: Omnidelta never writes to them.</p>
          <ul className="others-list">
            {data.others.map((a) => (
              <li key={`${a.repo.owner}/${a.repo.name}`}>
                <Link to={`/apps/${a.repo.owner}/${a.repo.name}`}>
                  {a.repo.owner}/{a.repo.name}
                </Link>
                <span className="app-line">{appLine(a)}</span>
              </li>
            ))}
          </ul>
        </section>
      )}
      <Toast message={toast} />
    </div>
  );
}
