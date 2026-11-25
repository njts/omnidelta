import { useSearchParams } from "react-router";
import type { Connection } from "../api/api.gen";
import { useCheckConnections, useConnections, useGitHubApp } from "../api/queries";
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
function ConnectionRow({ c }: { c: Connection }) {
  const tone = c.status === "ok" ? "ok" : c.status === "failing" || c.required ? "bad" : "off";
  const detail = c.status === "missing" && c.fallback ? `${c.detail} Without it: ${c.fallback}` : c.detail;
  return (
    <li className="conn">
      <p className="conn-head">
        <span className="conn-name">{c.name}</span>
        {c.required && <span className="card-note">Required</span>}
        <span className={`conn-status conn-${tone}`}>{statusLabels[c.status]}</span>
      </p>
      <p className="conn-role">{c.role}</p>
      {detail && <p className="item-note">{detail}</p>}
    </li>
  );
}

/** Every connector and credential, checked on the Sprite, with a way to check again. */
function Connections() {
  const conns = useConnections();
  const check = useCheckConnections();
  const checked = conns.data ? new Date(conns.data.checkedAt) : undefined;
  return (
    <section className="settings-section" aria-labelledby="settings-conns">
      <div className="settings-head">
        <h2 id="settings-conns">Connections</h2>
        <button type="button" className="btn-quiet" onClick={() => check.mutate()} disabled={check.isPending || conns.isPending}>
          {check.isPending ? "Checking…" : "Check again"}
        </button>
      </div>
      <p>GitHub and Claude are required. Without any other, Omnidelta does the work another way, and says how below.</p>
      {conns.isPending && <Skeleton lines={6} label="Checking each connection" />}
      {conns.isError && <ErrorState title="The connections could not be checked" error={conns.error} onRetry={() => void conns.refetch()} />}
      {check.isError && (
        <p className="settings-return error" role="alert">
          The check did not finish: {check.error.message}
        </p>
      )}
      {conns.data && (
        <>
          <p className={conns.data.ready ? "item-note" : "settings-return error"} role="status">
            {conns.data.ready ? "Everything required works." : "Something required is missing or failing: Omnidelta cannot watch repos until it works."}{" "}
            Checked at {checked?.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })}.
          </p>
          <ul className="conns">
            {conns.data.items.map((c) => (
              <ConnectionRow key={c.key} c={c} />
            ))}
          </ul>
        </>
      )}
    </section>
  );
}

export function SettingsPage() {
  const app = useGitHubApp();
  const [params] = useSearchParams();
  const back = returns[params.get("github") ?? ""];

  return (
    <div className="page page-narrow">
      <div className="page-head">
        <h1>Settings</h1>
        <p className="meta">How Omnidelta works on your repos.</p>
      </div>

      <Connections />

      <section className="settings-section" aria-labelledby="settings-prs">
        <h2 id="settings-prs">Pull requests</h2>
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
              Pull requests are opened as you{app.data.owner ? ` (${app.data.owner})` : ""}, through the GitHub connector. Give Omnidelta
              its own GitHub App and they come from the app's bot instead, under its own name and logo.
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
              GitHub asks you to confirm. Omnidelta then keeps the app's private key on this Sprite, readable only by it, and takes you
              to choose the repos the app may write to: contents, pull requests and labels, nothing else.
            </p>
          </div>
        )}
      </section>
    </div>
  );
}
