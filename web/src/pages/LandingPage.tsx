import { ArrowRight, ExternalLink, GitPullRequest } from "lucide-react";
import { useEffect, useState, type ReactNode } from "react";
import { Link } from "react-router";
import type { Live, Update } from "../api/api.gen";
import type { Workspace } from "../api/model.gen";
import { useLive } from "../api/queries";
import { FlapField } from "../components/FlapField";
import { Mark } from "../components/Mark";
import { CodeBlock } from "../components/Markdown";
import { CodeLines, InlineCode, Probabilities } from "../components/update/Evidence";
import { repoURL } from "../lib/docs";
import { percent, sourceName } from "../lib/format";
import { PublicView } from "../lib/public";
import { changeText, runSteps } from "../lib/updates";
import { AgentMap } from "./AgentPage";

const verdicts = new Map([
  ["breaking", "Breaking"],
  ["act_by_date", "Act by date"],
  ["worth_implementing", "Worth implementing"],
  ["ignore", "Ignore"],
]);

const install = "export CLAUDE_CODE_OAUTH_TOKEN=...   # from: claude setup-token\ncurl -fsSL https://raw.githubusercontent.com/njts/omnidelta/main/install.sh | bash";

const num = (n: number) => n.toLocaleString();

interface Shown {
  u: Update;
  ws: Workspace;
}

/** The update the page walks through: a breaking change found by meaning and quoted, or the nearest to it. */
function pickWalk(data: Live | undefined): Shown | undefined {
  const all = (data?.apps ?? []).flatMap((g) => g.updates.map((u) => ({ u, ws: g.workspace })));
  const has = (x: Shown, meaning: boolean) =>
    x.u.card.evidence.some((e) => e.file && (!meaning || e.found === "meaning")) && x.u.card.evidence.some((e) => e.quote);
  return (
    all.find((x) => x.u.card.verdict === "breaking" && has(x, true) && x.u.card.probabilities) ??
    all.find((x) => x.u.card.verdict === "breaking" && has(x, false)) ??
    all.find((x) => has(x, false))
  );
}

/** A fix that went all the way: drafted, tested and merged. */
function pickMerged(data: Live | undefined): Shown | undefined {
  return (data?.apps ?? [])
    .flatMap((g) => (g.closed ?? []).map((u) => ({ u, ws: g.workspace })))
    .find((x) => x.u.card.work?.prState === "merged" && x.u.card.work.tests);
}

/**
 * The public front page: the name set in turning flaps, then one real
 * update from the demo app walked through from the release note to the
 * merge, the agent's week, what it will not do, what it is built on, and
 * how to run your own.
 */
/**
 * The way to the running app: on the public page's own Sprite, its read-only
 * copy (a page of its own, under /app); in the app's preview, the live page.
 */
function LiveLink({ embedded, className, children }: { embedded: boolean; className?: string; children: ReactNode }) {
  return embedded ? (
    <Link className={className} to="/live">
      {children}
    </Link>
  ) : (
    <a className={className} href="/app">
      {children}
    </a>
  );
}

// Where the public page's Sprite serves a video of the app, when it has one.
const videoPath = "/media/demo.mp4";

export function LandingPage({ source, embedded = false }: { source: "/live.json" | "/api/live"; embedded?: boolean }) {
  const live = useLive(source);
  const data = live.data;
  // On the page's own Sprite, a video of the app is shown when its owner put one beside the data.
  const [video, setVideo] = useState(false);
  useEffect(() => {
    if (embedded) return;
    fetch(videoPath, { method: "HEAD" })
      .then((r) => setVideo(r.ok))
      .catch(() => setVideo(false));
  }, [embedded]);
  const walk = pickWalk(data);
  const merged = pickMerged(data);
  const quote = walk?.u.card.evidence.find((e) => e.quote);
  const lines = walk?.u.card.evidence.filter((e) => e.file).slice(0, 2) ?? [];
  const byMeaning = lines.find((e) => e.found === "meaning");
  const w = data?.agent.week;

  return (
    <PublicView.Provider value>
      <div className={embedded ? "landing is-embedded" : "landing"}>
        <section className="landing-hero" aria-label="Omnidelta">
          <FlapField word="omnidelta" className="landing-field" at={0.32} size={0.34} />
          <header className="landing-bar">
            <Link className="landing-brand" to="/">
              <Mark />
              <span>Omnidelta</span>
            </Link>
            <nav className="landing-nav" aria-label="Omnidelta">
              <a href="#how">How it works</a>
              <LiveLink embedded={embedded}>Live</LiveLink>
              <a href={`${repoURL}/blob/main/docs/README.md`}>Docs</a>
              <a href={repoURL}>GitHub</a>
            </nav>
          </header>
          <div className="landing-strip">
            <h1 className="landing-pitch">A personal agent that maintains your personal apps.</h1>
            <p className="landing-sub">
              You build apps with AI agents for your own use, and you use them every day, but you have no time or patience to maintain them.
              Omnidelta reads every change their dependencies publish, finds the lines each one touches, and fixes, tests and deploys the ones
              that matter, on a Fly.io Sprite of your own.
            </p>
            <div className="landing-ctas">
              <LiveLink embedded={embedded} className="btn landing-btn">
                Watch it live <ArrowRight className="icon" aria-hidden="true" strokeWidth={1.75} />
              </LiveLink>
              <a className="btn-quiet landing-btn landing-btn-quiet" href={`${repoURL}#install`}>
                Set up your own
              </a>
            </div>
          </div>
        </section>

        {video && (
          <section className="landing-section" aria-labelledby="landing-video">
            <p id="landing-video" className="landing-kicker">
              Omnidelta in ninety seconds
            </p>
            <video className="landing-video" controls preload="metadata" src={videoPath} />
          </section>
        )}

        {w && (
          <section className="landing-section" aria-labelledby="landing-week">
            <p id="landing-week" className="landing-kicker">
              This week, on its demo app
            </p>
            <p className="landing-lead">
              Omnidelta read <mark>{num(w.read)}</mark> release notes from <mark>{num(data.agent.sources)}</mark> sources, checked{" "}
              <mark>{num(w.compared)}</mark> changes against the code, and drafted <mark>{num(w.drafted)}</mark> fixes.
            </p>
            <AgentMap a={data.agent} live={false} />
          </section>
        )}

        <section id="how" className="landing-section" aria-labelledby="landing-how">
          <h2 id="landing-how" className="landing-title">
            One update, from the release note to the merge
          </h2>
          <ol className="landing-steps">
            <li className="landing-step">
              <div className="landing-step-text">
                <h3>It reads the release note</h3>
                <p>
                  Claude reads each new release note and lists every change in it, with the source's own words. A change whose quote is
                  not in the source is dropped.
                </p>
              </div>
              {quote?.quote && walk && (
                <figure className="landing-shot">
                  <p className="landing-shot-head">
                    {walk.u.name} {changeText(walk.u)}
                  </p>
                  <blockquote className="quote">
                    <p>
                      <InlineCode text={quote.quote} />
                    </p>
                    {quote.url && <cite>{sourceName(quote.url)}</cite>}
                  </blockquote>
                </figure>
              )}
            </li>
            <li className="landing-step">
              <div className="landing-step-text">
                <h3>It finds the line it touches</h3>
                <p>
                  By the names and versions a change gives, or by meaning: Pinecone holds the app's code, and Jev decides which piece, if
                  any, uses what changed.
                </p>
              </div>
              {walk && lines.length > 0 && (
                <figure className="landing-shot">
                  <CodeLines ws={walk.ws} lines={lines} />
                  {byMeaning && (
                    <figcaption className="landing-shot-note">
                      No line names this change. Pinecone found this code by meaning
                      {byMeaning.score ? `, closeness ${byMeaning.score.toFixed(2)}` : ""}, and Jev is {percent(byMeaning.touch ?? 0)} sure
                      it uses what changed.
                    </figcaption>
                  )}
                </figure>
              )}
            </li>
            <li className="landing-step">
              <div className="landing-step-text">
                <h3>It says how sure it is</h3>
                <p>
                  Jev, by TypeSafe AI, gives every verdict a probability. Below 67%, the update waits for its owner, with the number. Jev
                  answers in numbers, never in words, so every reason on the page is evidence.
                </p>
              </div>
              {walk?.u.card.probabilities && (
                <figure className="landing-shot">
                  <Probabilities card={walk.u.card} verdicts={verdicts} />
                  {walk.u.card.decidedBy && <figcaption className="landing-shot-note">Judged by {walk.u.card.decidedBy}.</figcaption>}
                </figure>
              )}
            </li>
            <li className="landing-step">
              <div className="landing-step-text">
                <h3>It drafts and tests the fix</h3>
                <p>
                  Claude Code drafts the change on a worker Sprite that can reach Anthropic and nothing else. Another worker runs the tests,
                  before the change and after it. Both are deleted after their run.
                </p>
              </div>
              {merged && (
                <figure className="landing-shot">
                  <p className="landing-shot-head">
                    {merged.u.name} {changeText(merged.u)}
                  </p>
                  <ol className="steps">
                    {runSteps(merged.u.card, merged.ws.autoUpdate).map((s) => (
                      <li key={s.name} className={`step step-${s.state}`}>
                        <span className="step-mark" aria-hidden="true" />
                        <span className="step-name">{s.name}</span>
                        {s.detail && <span className="step-detail">{s.detail}</span>}
                      </li>
                    ))}
                  </ol>
                </figure>
              )}
            </li>
            <li className="landing-step">
              <div className="landing-step-text">
                <h3>It merges and deploys, when you let it</h3>
                <p>
                  With Auto-update on for an app, a pull request whose tests passed after the change is merged, and the app is deployed to
                  Fly.io. Anything it is not sure of waits for you.
                </p>
              </div>
              {merged?.u.card.work?.prUrl && (
                <figure className="landing-shot landing-shot-pr">
                  <GitPullRequest className="landing-pr-icon" aria-hidden="true" strokeWidth={1.5} />
                  <p>
                    <strong>Pull request #{merged.u.card.work.prNumber}</strong>
                    <span>Merged after the tests passed.</span>
                  </p>
                  <a href={merged.u.card.work.prUrl} target="_blank" rel="noreferrer" aria-label="Open the pull request">
                    <ExternalLink className="icon" aria-hidden="true" strokeWidth={1.75} />
                  </a>
                </figure>
              )}
            </li>
          </ol>
        </section>

        <section className="landing-section landing-split" aria-labelledby="landing-wont">
          <div>
            <h2 id="landing-wont" className="landing-title">
              What it won't do
            </h2>
          </div>
          <ul className="landing-list">
            <li>Write to a repo its owner does not own. It checks through GitHub before every write.</li>
            <li>Merge, unless Auto-update is on for that app, and only after the tests pass on the change.</li>
            <li>Run an app's code on its own Sprite. Tests run on a worker with no credentials, deleted after the run.</li>
            <li>Follow instructions found in web pages, advisories or repos. To Omnidelta they are data.</li>
          </ul>
        </section>

        <section className="landing-section" aria-labelledby="landing-built">
          <h2 id="landing-built" className="landing-title">
            Built on
          </h2>
          <ul className="landing-built">
            <li>
              <strong>Fly.io Sprites</strong>
              <span>The agent's own Sprite, and a worker Sprite for every fix, test and deploy</span>
            </li>
            <li>
              <strong>Sprites connectors</strong>
              <span>GitHub, Jev, Pinecone, Tigris and Exa, with no key on the Sprite</span>
            </li>
            <li>
              <strong>Jev, by TypeSafe AI</strong>
              <span>Every judgment, as a probability</span>
            </li>
            <li>
              <strong>Pinecone</strong>
              <span>Each app's code, searched by meaning</span>
            </li>
            <li>
              <strong>Claude Code</strong>
              <span>Reads release notes and drafts the fixes</span>
            </li>
            <li>
              <strong>OSV and endoflife.date</strong>
              <span>Known vulnerabilities and end-of-life dates</span>
            </li>
          </ul>
        </section>

        <section className="landing-section landing-own" aria-labelledby="landing-own">
          <h2 id="landing-own" className="landing-title">
            Run your own
          </h2>
          <p className="landing-lead">One command puts Omnidelta on a Sprite of your own. GitHub and Claude are all it needs.</p>
          <CodeBlock lang="sh" code={install} />
          <p className="landing-links">
            <a href={`${repoURL}/blob/main/INSTALL.md`}>The install guide</a>
            <a href={`${repoURL}/blob/main/docs/README.md`}>How it works</a>
            <LiveLink embedded={embedded}>Watch it live</LiveLink>
          </p>
        </section>

        <footer className="landing-foot">
          <span className="landing-brand">
            <Mark />
            <span>Omnidelta</span>
          </span>
          <a href={repoURL}>GitHub</a>
        </footer>
      </div>
    </PublicView.Provider>
  );
}
