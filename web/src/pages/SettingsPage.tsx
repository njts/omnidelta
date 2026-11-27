import { useSearchParams } from "react-router";
import type { Connection } from "../api/api.gen";
import { useEffect, useState, type FormEvent } from "react";
import { AgentSettingsSections } from "../components/settings/AgentSettings";
import { PublicPageSettings } from "../components/settings/PublicPage";
import { useCheckConnections, useConnections, useFly, useGitHubApp, useSetFly } from "../api/queries";
import { ErrorState, Skeleton } from "../components/States";

const logo = "/assets/slack-avatar-light.png";

// What a return from GitHub means, by the ?github= it brings.
const returns: Record<string, { text: string; error?: boolean }> = {
  installed: { text: "The Omnidelta app is installed. Pull requests now come from it." },
  failed: { text: "GitHub created the app, but Omnidelta could not finish setting it up. The service log has the reason.", error: true },
  expired: { text: "That setup link has expired or was not started here. Start again below.", error: true },
};

const statusLabels: Record<Connection["status"], string> = { ok: "Working", missing: "Not connected", failing: "Failing" };

/** One connection: what it is for, whether it works, and what Omnidelta does without it. */
/** One connection in two lines: a working one says what it found; one that is not says what it is for, and how to fix it. */
function ConnectionRow({ c }: { c: Connection }) {
  const tone = c.status === "ok" ? "ok" : c.status === "failing" || c.required ? "bad" : "off";
  const fix = c.status === "missing" && c.fallback ? `${c.detail} Without it: ${c.fallback}` : c.detail;
  return (
    <li className="conn">
      <p className="conn-head">
        <span className="conn-name">{c.name}</span>
        {c.required && <span className="card-note">Required</span>}
        {c.via === "connector" && <span className="card-note">Sprites connector</span>}
        {c.via === "sprite" && <span className="card-note">Kept on this Sprite</span>}
        {c.key === "fly" && c.status !== "ok" && (
          <a className="conn-action" href="#fly">
            Add a token
          </a>
        )}
        <span className={`conn-status conn-${tone}`}>{statusLabels[c.status]}</span>
      </p>
      {c.status === "ok" ? <p className="conn-role">{c.detail || c.role}</p> : <p className="conn-role">{c.role}</p>}
      {c.status !== "ok" && fix && <p className="item-note">{fix}</p>}
    </li>
  );
}

/** Every connector and credential, checked on the Sprite, with a way to check again. */
function Connections() {
  const conns = useConnections();
  const check = useCheckConnections();
  const checked = conns.data ? new Date(conns.data.checkedAt) : undefined;
  return (
    <section id="connections" className="settings-section" aria-labelledby="settings-conns">
      <div className="settings-aside">
        <h2 id="settings-conns">Connections</h2>
        <p>GitHub and Claude are required. Without any other, Omnidelta does the work another way.</p>
        <p>
          A Sprites connector keeps its service's key off this Sprite. A credential no connector can carry is kept on it, in a file only its own
          user can read.
        </p>
        <button type="button" className="btn-quiet btn-small" onClick={() => check.mutate()} disabled={check.isPending || conns.isPending}>
          {check.isPending ? "Checking…" : "Check again"}
        </button>
      </div>
      <div className="settings-main">
        {conns.isPending && <Skeleton lines={6} label="Checking each connection" />}
        {conns.isError && (
          <ErrorState title="The connections could not be checked" error={conns.error} onRetry={() => void conns.refetch()} />
        )}
        {check.isError && (
          <p className="settings-return error" role="alert">
            The check did not finish: {check.error.message}
          </p>
        )}
        {conns.data && (
          <>
            <p className={conns.data.ready ? "item-note" : "settings-return error"} role="status">
              {conns.data.ready
                ? "Everything required works."
                : "Something required is missing or failing: Omnidelta cannot watch repos until it works."}{" "}
              Checked at {checked?.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", hour12: false })}.
            </p>
            <ul className="conns">
              {conns.data.items.map((c) => (
                <ConnectionRow key={c.key} c={c} />
              ))}
            </ul>
          </>
        )}
      </div>
    </section>
  );
}

/** The Fly.io organization and token Omnidelta deploys with. The token is checked, then kept on the Sprite; it is never shown again. */
function FlySettings() {
  const fly = useFly();
  const save = useSetFly();
  const [org, setOrg] = useState<string | null>(null);
  const [token, setToken] = useState("");
  const orgValue = org ?? fly.data?.org ?? "personal";
  const submit = (e: FormEvent) => {
    e.preventDefault();
    save.mutate({ org: orgValue, token: token.trim() }, { onSuccess: () => setToken("") });
  };
  return (
    <section id="fly" className="settings-section" aria-labelledby="settings-fly">
      <div className="settings-aside">
        <h2 id="settings-fly">Fly.io</h2>
        <p>Omnidelta deploys an app after Auto-update merges an update, and when you press Deploy to Fly.io.</p>
      </div>
      <div className="settings-main">
        <p>
          It needs an org deploy token: run <code className="inline-code">fly tokens create org</code> and paste what it prints.
        </p>
        {fly.data && (
          <p className={fly.data.ready ? "settings-return" : "item-note"} role="status">
            {fly.data.ready ? `Connected to the ${fly.data.org} organization.` : "Not connected: nothing is deployed."}
          </p>
        )}
        <form className="fly-form" onSubmit={submit}>
          <label>
            <span>Organization</span>
            <input value={orgValue} onChange={(e) => setOrg(e.target.value)} autoComplete="off" spellCheck={false} />
          </label>
          <label>
            <span>{fly.data?.ready ? "Replace the token" : "Token"}</span>
            <input type="password" value={token} onChange={(e) => setToken(e.target.value)} autoComplete="off" placeholder="FlyV1 fm2_…" />
          </label>
          <button type="submit" className="btn" disabled={save.isPending || (!token.trim() && orgValue === fly.data?.org)}>
            {save.isPending ? "Checking" : "Save"}
          </button>
        </form>
        {save.isError && (
          <p className="settings-return error" role="alert">
            {save.error.message}
          </p>
        )}
      </div>
    </section>
  );
}

// The page's sections, in order, for the index at its left.
const sections = [
  { id: "agent", label: "Agent" },
  { id: "models", label: "Models" },
  { id: "judgment", label: "Judgment" },
  { id: "code-search", label: "Finding the code" },
  { id: "auto-update", label: "Auto-update" },
  { id: "connections", label: "Connections" },
  { id: "fly", label: "Fly.io" },
  { id: "pull-requests", label: "Pull requests" },
  { id: "public-page", label: "Public page" },
];

/** Which section is in view, for the index to mark. */
function useSectionInView(): string {
  const [current, setCurrent] = useState(sections[0]!.id);
  useEffect(() => {
    const seen = new Map<string, boolean>();
    const io = new IntersectionObserver(
      (entries) => {
        for (const e of entries) seen.set(e.target.id, e.isIntersecting);
        const first = sections.find((x) => seen.get(x.id));
        if (first) setCurrent(first.id);
      },
      { rootMargin: "-20% 0px -60% 0px" },
    );
    for (const x of sections) {
      const el = document.getElementById(x.id);
      if (el) io.observe(el);
    }
    return () => io.disconnect();
  });
  return current;
}

export function SettingsPage() {
  const app = useGitHubApp();
  const [params] = useSearchParams();
  const back = returns[params.get("github") ?? ""];
  const current = useSectionInView();

  return (
    <div className="page page-narrow settings-page">
      <div className="page-head">
        <h1>Settings</h1>
        <p className="lead">How the agent works, what it connects to, and who it acts as on GitHub.</p>
      </div>

      <div className="settings-layout">
        <nav className="settings-nav" aria-label="Settings">
          {sections.map((x) => (
            <a key={x.id} href={`#${x.id}`} aria-current={current === x.id ? "true" : undefined}>
              {x.label}
            </a>
          ))}
        </nav>
        <div className="settings-content">
          <AgentSettingsSections />

          <Connections />

          <FlySettings />

          <section id="pull-requests" className="settings-section" aria-labelledby="settings-prs">
            <div className="settings-aside">
              <h2 id="settings-prs">Pull requests</h2>
              <p>Who opens them on your repos.</p>
            </div>
            <div className="settings-main">
              {back && (
                <p className={back.error ? "settings-return error" : "settings-return"} role={back.error ? "alert" : "status"}>
                  {back.text}
                </p>
              )}
              {app.isPending && <Skeleton lines={3} label="Loading" />}
              {app.isError && <ErrorState title="Settings did not load" error={app.error} onRetry={() => void app.refetch()} />}

              {app.data?.ready && (
                <div className="settings-body">
                  <div className="settings-identity">
                    <img src={logo} alt="" width={48} height={48} />
                    <p>
                      Pull requests come from <strong>{app.data.bot}</strong>, Omnidelta's own GitHub App. It writes only to the repos you
                      install it on, and only after checking they are yours. GitHub marks its commits as verified.
                    </p>
                  </div>
                  <ul className="settings-actions">
                    <li>
                      <a href={app.data.installUrl} target="_blank" rel="noreferrer">
                        Choose its repos
                      </a>
                    </li>
                    <li>
                      <a href={app.data.settingsUrl} target="_blank" rel="noreferrer">
                        Change its logo and colour
                      </a>
                      <span className="item-note">
                        Under Display information, upload the{" "}
                        <a href={logo} download="omnidelta-logo.png">
                          Omnidelta logo
                        </a>{" "}
                        and set the badge colour to FFD31A.
                      </span>
                    </li>
                  </ul>
                </div>
              )}

              {app.data && !app.data.ready && (
                <div className="settings-body">
                  <p>
                    Pull requests are opened as you{app.data.owner ? ` (${app.data.owner})` : ""}, through the GitHub connector. Give
                    Omnidelta its own GitHub App and they come from the app's bot instead, under its own name and logo.
                  </p>
                  {app.data.createUrl && app.data.manifest && (
                    <form method="post" action={app.data.createUrl}>
                      <input type="hidden" name="manifest" value={app.data.manifest} />
                      <button type="submit" className="btn">
                        Create the Omnidelta app on GitHub
                      </button>
                    </form>
                  )}
                  <p className="item-note">
                    GitHub asks you to confirm. Omnidelta then keeps the app's private key on this Sprite, readable only by it, and takes
                    you to choose the repos the app may write to: contents, pull requests and labels, nothing else.
                  </p>
                </div>
              )}
            </div>
          </section>

          <PublicPageSettings />
        </div>
      </div>
    </div>
  );
}
