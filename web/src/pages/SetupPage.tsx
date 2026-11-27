import type { ReactNode } from "react";
import { Link } from "react-router";
import type { Connection } from "../api/api.gen";
import { useAgent, useApps, useCheckConnections, useConnections, useGitHubApp } from "../api/queries";
import { Chip } from "../components/Chip";
import { CodeBlock } from "../components/Markdown";
import type { Tone } from "../lib/updates";

const installURL = "https://raw.githubusercontent.com/njts/omnidelta/main/install.sh";

type StepState = "done" | "needed" | "failing" | "optional" | "checking";

const stepTone: Record<StepState, Tone> = { done: "done", needed: "attention", failing: "failure", optional: "quiet", checking: "quiet" };

const stateLabels: Record<StepState, string> = {
  done: "Done",
  needed: "To do",
  failing: "Failing",
  optional: "Optional",
  checking: "Checking",
};

interface Step {
  key: string;
  title: string;
  state: StepState;
  status?: ReactNode; // what this install has, when known
  body: ReactNode; // what the step is for, and how to do it
}

/** A connection's state as a step's: failing beats missing; a missing optional one stays optional. */
function connState(c: Connection | undefined, required: boolean): StepState {
  if (!c) return "checking";
  if (c.status === "ok") return "done";
  if (c.status === "failing") return "failing";
  return required ? "needed" : "optional";
}

const connLabels: Record<Connection["status"], string> = { ok: "Working", missing: "Not connected", failing: "Failing" };

/**
 * Setting Omnidelta up, as a checklist of this install: each step says what
 * it is for, how to do it, and whether it is done, from the same checks as
 * Settings.
 */
export function SetupPage() {
  const agent = useAgent();
  const conns = useConnections();
  const check = useCheckConnections();
  const gh = useGitHubApp();
  const apps = useApps();
  const a = agent.data;
  const byKey = new Map((conns.data?.items ?? []).map((c) => [c.key, c]));
  const sprite = a?.sprite || "omnidelta-main";
  const connectors = (conns.data?.items ?? []).filter((c) => c.via === "connector");
  const github = byKey.get("github");
  const watched = (apps.data?.apps ?? []).filter((x) => x.workspace?.watching);
  const auto = watched.filter((x) => x.workspace?.autoUpdate).length;

  const steps: Step[] = [
    {
      key: "install",
      title: "Install it on a Sprite",
      state: !a ? "checking" : a.sprite ? "done" : "needed",
      status: a?.sprite ? (
        <>
          Running on the Sprite <code className="inline-code">{a.sprite}</code>
          {a.version && <>, version {a.version}</>}.
        </>
      ) : a ? (
        "This copy runs outside a Sprite."
      ) : undefined,
      body: (
        <>
          <p>
            One command on your own machine creates the Sprite, puts the latest release on it, keeps your Claude credential in a folder only
            the service can read, and starts Omnidelta behind the Sprite's private URL. It needs the <code className="inline-code">sprite</code>{" "}
            CLI, signed in, and installs nothing on your machine.
          </p>
          <CodeBlock
            lang="sh"
            code={`export CLAUDE_CODE_OAUTH_TOKEN=...   # from: claude setup-token\ncurl -fsSL ${installURL} | bash`}
          />
        </>
      ),
    },
    {
      key: "connectors",
      title: "Add the connectors",
      state: !conns.data ? "checking" : connectors.some((c) => c.status === "failing") ? "failing" : connState(github, true),
      status: conns.data ? `${connectors.filter((c) => c.status === "ok").length} of ${connectors.length} connected.` : undefined,
      body: (
        <>
          <p>
            In the Fly dashboard, open your organization, then Sprites, then Connectors. Give each one the access policy{" "}
            <strong>name prefix</strong> <code className="inline-code">{sprite}</code>, so this Sprite reaches it and the worker Sprites do not.
            The service's key stays in your Fly.io account and never reaches the Sprite.
          </p>
          {connectors.length > 0 && (
            <ul className="setup-conns">
              {connectors.map((c) => (
                <li key={c.key}>
                  <span className="setup-conn-name">
                    {c.name}
                    {c.required && <span className="card-note"> Required</span>}
                  </span>
                  <span className={`setup-conn-state is-${c.status}`}>{connLabels[c.status]}</span>
                  <span className="setup-conn-role">{c.status === "ok" ? c.detail || c.role : c.fallback ? `Without it: ${c.fallback}` : c.role}</span>
                </li>
              ))}
            </ul>
          )}
        </>
      ),
    },
    {
      key: "claude",
      title: "Give it Claude",
      state: conns.data ? connState(byKey.get("claude"), true) : "checking",
      status: byKey.get("claude")?.detail,
      body: (
        <p>
          Claude reads release notes into changes and drafts fixes. Use one credential, not both: a subscription token from{" "}
          <code className="inline-code">claude setup-token</code>, or a Console API key. The install asks for it and keeps it on the Sprite.
        </p>
      ),
    },
    {
      key: "workers",
      title: "Let it draft and test fixes",
      state: conns.data ? connState(byKey.get("sprites"), false) : "checking",
      status: byKey.get("sprites")?.status === "ok" ? "Fixes are drafted and tested on worker Sprites." : undefined,
      body: (
        <>
          <p>
            A Sprites token lets Omnidelta create a worker Sprite for each fix and another for its tests, each deleted after its run. Without
            it, changes are found and judged, but no fix is drafted. Run the install again with the token set:
          </p>
          <CodeBlock lang="sh" code={`export SPRITES_TOKEN=...   # org-slug/org-id/token-id/token-value\ncurl -fsSL ${installURL} | bash`} />
        </>
      ),
    },
    {
      key: "bot",
      title: "Pull requests from its own bot",
      state: !gh.data ? "checking" : gh.data.ready ? "done" : "optional",
      status: gh.data?.ready && gh.data.bot ? `Pull requests come from ${gh.data.bot}.` : undefined,
      body: (
        <p>
          Without it, pull requests are opened as you, through the GitHub connector. With it, they come from Omnidelta's own GitHub App, on
          the repos you choose. <Link to="/settings#pull-requests">Create it in Settings</Link>
        </p>
      ),
    },
    {
      key: "fly",
      title: "Deploys to Fly.io",
      state: conns.data ? connState(byKey.get("fly"), false) : "checking",
      status: byKey.get("fly")?.status === "ok" ? byKey.get("fly")?.detail : undefined,
      body: (
        <p>
          A Fly.io org deploy token, from <code className="inline-code">fly tokens create org</code>, lets Auto-update deploy an app after a
          merge, and Deploy to Fly.io prepare an app that is not there yet. <Link to="/settings#fly">Add it in Settings</Link>
        </p>
      ),
    },
    {
      key: "waker",
      title: "Wake it every hour",
      state: "optional",
      body: (
        <>
          <p>
            A Sprite at rest runs nothing until a request reaches its URL. The waker is a scheduled Fly Machine that calls Omnidelta once an
            hour, so sources are read while nobody has the page open. It needs the <code className="inline-code">fly</code> CLI, signed in.
          </p>
          <CodeBlock lang="sh" code={`export SPRITES_TOKEN=...\nexport OMNIDELTA_WAKER=1\ncurl -fsSL ${installURL} | bash`} />
        </>
      ),
    },
    {
      key: "apps",
      title: "Choose the apps to look after",
      state: !apps.data ? "checking" : watched.length > 0 ? "done" : "needed",
      status:
        watched.length > 0
          ? `Watching ${watched.length} ${watched.length === 1 ? "app" : "apps"}, ${auto} with Auto-update.`
          : undefined,
      body: (
        <p>
          Turn on <strong>Watch</strong> for an app to see every update that touches its code. Turn on <strong>Auto-update</strong> and it
          applies them: tests first, a merge when they pass, then a deploy. <Link to="/apps">Open Apps</Link>
        </p>
      ),
    },
  ];

  const done = steps.filter((s) => s.state === "done").length;
  const required = steps.filter((s) => s.state === "needed" || s.state === "failing");

  return (
    <div className="page page-narrow setup-page">
      <div className="page-head">
        <h1>Set up</h1>
        <p className="lead">Your own Omnidelta on a Sprite: one command, a few connectors, then the apps to look after.</p>
      </div>

      <div className="setup-summary" role="status">
        <p>
          <span className="setup-count">
            {done} of {steps.length}
          </span>{" "}
          done.{" "}
          {required.length === 0
            ? "Everything it needs works; the rest is optional."
            : `Needs you: ${required.map((s) => s.title.toLowerCase()).join(", ")}.`}
        </p>
        <button type="button" className="btn-quiet btn-small" onClick={() => check.mutate()} disabled={check.isPending}>
          {check.isPending ? "Checking…" : "Check again"}
        </button>
      </div>
      {conns.isError && (
        <p className="settings-return error" role="alert">
          The connections could not be checked: {conns.error.message}
        </p>
      )}

      <ol className="setup-steps">
        {steps.map((s, i) => (
          <li key={s.key} className={`setup-step is-${s.state}`}>
            <span className={s.state === "needed" || s.state === "failing" ? "setup-num flaps-accent" : "setup-num"} aria-hidden="true">
              <span className="flap-digits">
                {String(i + 1)
                  .padStart(2, "0")
                  .split("")
                  .map((d, j) => (
                    <span key={j} className={j === 0 && i < 9 ? "flap is-lead" : "flap"}>
                      {d}
                    </span>
                  ))}
              </span>
            </span>
            {/* A step that needs you is open; a finished or optional one is a line that opens on a press. */}
            <details className="setup-main" open={s.state === "needed" || s.state === "failing"}>
              <summary className="setup-summary-line">
                <h2 className="setup-title">{s.title}</h2>
                <Chip tone={stepTone[s.state]}>{stateLabels[s.state]}</Chip>
                {s.status && <span className="setup-status">{s.status}</span>}
              </summary>
              <div className="setup-body">{s.body}</div>
            </details>
          </li>
        ))}
      </ol>

      <details className="setup-after">
        <summary>Update it, or remove it</summary>
        <p>Run the install again for a new version: the credentials already on the Sprite are kept. To remove Omnidelta:</p>
        <CodeBlock lang="sh" code={`sprite destroy ${sprite}`} />
        <p>
          Then delete the connectors in the Fly dashboard, and the waker's Fly app if you made one. Every step in detail:{" "}
          <Link to="/docs/install">the install guide</Link>.
        </p>
      </details>
    </div>
  );
}
