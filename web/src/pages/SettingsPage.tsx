import { useSearchParams } from "react-router";
import { useGitHubApp } from "../api/queries";
import { ErrorState, Skeleton } from "../components/States";

const logo = "/assets/slack-avatar-light.png";

// What a return from GitHub means, by the ?github= it brings.
const returns: Record<string, { text: string; error?: boolean }> = {
  installed: { text: "The Omnidelta app is installed. Pull requests now come from it." },
  failed: { text: "GitHub created the app, but Omnidelta could not finish setting it up. The service log has the reason.", error: true },
  expired: { text: "That setup link has expired or was not started here. Start again below.", error: true },
};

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
              its own GitHub App and they come from <strong>omnidelta[bot]</strong> instead, under its own name and logo.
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
