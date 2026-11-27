import { Link } from "react-router";
import type { Agent } from "../api/api.gen";
import type { Activity } from "../api/model.gen";
import { useActivity, useAgent, useBoardUpdates, useMeta } from "../api/queries";
import { Flaps } from "../components/Flaps";
import { Monogram } from "../components/Monogram";
import { EmptyState, ErrorState, Skeleton } from "../components/States";
import { Toast } from "../components/Toast";
import { findItem, useUpdateActions } from "../components/update/actions";
import { UpdateSheet } from "../components/update/UpdateSheet";
import { departureStatus, departures, movedAt, runningItems } from "../lib/agent";
import type { BoardItem } from "../lib/board";
import { elapsed, until, useNow } from "../lib/clock";
import { percent, weekday } from "../lib/format";
import { usePublicView } from "../lib/public";
import { triage, waitingItems } from "../lib/triage";
import { activityLink, activityText, changeText, itemState, runSteps, shortTitle } from "../lib/updates";

// Times as a departure board gives them: 24-hour, hours and minutes, with the
// day in front when it is not today.
const clock = (iso: string | undefined, now: Date) => {
  if (!iso) return "";
  const t = new Date(iso);
  const time = t.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", hour12: false });
  return t.toDateString() === now.toDateString() ? time : `${weekday(t)} ${time}`;
};
const num = (n: number) => n.toLocaleString();
const plural = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`;
// Who decides on each change: Jev, or Claude standing in for it without the connector.
const judgeName = (decider: string | undefined) => (decider === "jev" ? "Jev" : decider === "llm" ? "Claude" : "");
const appsIn = (items: BoardItem[]) => new Set(items.map((b) => b.app.workspace.repo)).size;
// A check's words as a sentence, so the next one can follow.
const sentence = (s: string) => (/[.!?]$/.test(s.trim()) ? s.trim() : `${s.trim()}.`);
// "GitHub, Jev and Pinecone".
const andList = (names: string[]) => (names.length < 2 ? names.join("") : `${names.slice(0, -1).join(", ")} and ${names.at(-1)}`);
// Who the agent works for: you, or on the public page, its owner.
const useWho = () => (usePublicView() ? { you: "the owner", your: "the" } : { you: "you", your: "your" });

/** The agent's week in a sentence or two, the numbers marked, and what waits for you beside it. */
export function Briefing({ a, asking, onOpen }: { a: Agent; asking: BoardItem[]; onOpen: (b: BoardItem) => void }) {
  const pub = usePublicView();
  const { you, your } = useWho();
  const w = a.week;
  const worked = w.read + w.judged + w.drafted > 0;
  const manyApps = appsIn(asking) > 1;
  return (
    <section className="brief" aria-labelledby="brief-title">
      <div className="brief-text">
        <h1 id="brief-title" className="brief-lead">
          {worked ? (
            <>
              This week Omnidelta read <mark>{num(w.read)}</mark> release notes from <mark>{num(a.sources)}</mark> sources, checked{" "}
              <mark>{num(w.compared)}</mark> changes against {your} code, and drafted <mark>{num(w.drafted)}</mark> fixes.
            </>
          ) : (
            <>
              Omnidelta is watching <mark>{num(a.dependencies)}</mark> dependencies of {pub ? "" : "your "}<mark>{num(a.apps)}</mark>{" "}
              {a.apps === 1 ? "app" : "apps"} through <mark>{num(a.sources)}</mark> sources.
            </>
          )}
        </h1>
        <p className="brief-sub">
          {w.merged === 0 ? "Nothing merged yet" : `${plural(w.merged, "update", "updates")} merged once their tests passed`}
          {w.deployed > 0 && `, ${w.deployed} deployed to Fly.io`}.{" "}
          {asking.length === 0 ? `Nothing waits for ${you}.` : `${plural(asking.length, "update waits", "updates wait")} for ${you}.`}
        </p>
      </div>
      <aside className="brief-asks" aria-labelledby="asks-title">
        <h2 id="asks-title">
          Waiting for {you} <mark className="ask-count">{asking.length}</mark>
        </h2>
        {asking.length === 0 ? (
          <p className="brief-none">Nothing. The agent has it.</p>
        ) : (
          <ol>
            {asking.slice(0, 4).map((b) => {
              const st = itemState(b.item);
              const lead = b.item.lead;
              const why = st.label === "Not sure" && st.card.confidence ? `Not sure (${percent(st.card.confidence)})` : st.label;
              return (
                <li key={b.card.id}>
                  <button type="button" className="ask" onClick={() => onOpen(b)} data-tone={st.tone}>
                    <span className="ask-what">
                      <strong>{lead.name}</strong> <span className="u-change">{changeText(lead)}</span>
                      {manyApps && <span className="ask-app"> in {b.app.workspace.repo}</span>}
                    </span>
                    <span className="ask-why">{why}</span>
                    <span className="ask-title">{shortTitle(st.card.title, lead.name)}</span>
                  </button>
                </li>
              );
            })}
          </ol>
        )}
        {asking.length > 4 && !pub && (
          <Link className="brief-more" to="/updates">
            All {asking.length} in Updates
          </Link>
        )}
      </aside>
    </section>
  );
}

/** One update being worked on: its steps as a bar, what it is doing, and for how long. */
function NowRun({ b, now }: { b: BoardItem; now: Date }) {
  const w = b.card.work;
  const steps = runSteps(b.card, b.app.workspace.autoUpdate, b.app.deploy);
  return (
    <article className="now-run">
      <div className="now-head">
        <Monogram name={b.app.workspace.repo} />
        <span className="now-what">
          <strong>{b.item.lead.name}</strong> <span className="now-change">{changeText(b.item.lead)}</span>
        </span>
        <span className="now-time">{w ? elapsed(w.startedAt, now) : ""}</span>
      </div>
      <ol className="now-steps" aria-label="Steps">
        {steps.map((s) => (
          <li key={s.name} className={`now-step is-${s.state}`}>
            <span className="now-bar" aria-hidden="true" />
            <span className="now-name">
              {s.name}
              <span className="visually-hidden">: {s.state}</span>
            </span>
          </li>
        ))}
      </ol>
      <p className="now-detail">{w?.step}</p>
    </article>
  );
}

/** The console: what the agent watches and when it checks, and what it does now. */
export function Console({ a, running, now }: { a: Agent; running: BoardItem[]; now: Date }) {
  const pub = usePublicView();
  const live = running.length > 0 || a.busy.length > 0;
  const state = a.paused ? "Paused" : live ? "Working" : "Watching";
  return (
    <section className={["console", live && "is-live", a.paused && "is-paused"].filter(Boolean).join(" ")} aria-label="The agent now">
      <dl className="console-facts">
        <div className="console-state">
          <dt>Agent</dt>
          <dd>{state}</dd>
        </div>
        <div>
          <dt>Apps</dt>
          <dd>{num(a.apps)}</dd>
        </div>
        <div>
          <dt>Dependencies</dt>
          <dd>{num(a.dependencies)}</dd>
        </div>
        <div>
          <dt>Sources</dt>
          <dd>{num(a.sources)}</dd>
        </div>
        {a.meaning.connected && (
          <div>
            <dt>Code in Pinecone</dt>
            <dd>{a.meaning.on ? `${num(a.meaning.pieces)} pieces` : "Search off"}</dd>
          </div>
        )}
        <div>
          <dt>Last check</dt>
          <dd>{clock(a.lastCheck, now) || "Not yet"}</dd>
        </div>
        <div>
          <dt>Next check</dt>
          <dd>{a.paused ? "Paused" : a.nextCheck ? until(a.nextCheck, now) : "On the next wake"}</dd>
        </div>
      </dl>
      {a.sprite && (
        <p className="console-where">
          Runs on the Sprite <strong>{a.sprite}</strong>.
          {a.connectors.length > 0 && ` Reaches ${andList(a.connectors)} through Sprites connectors, so their keys never reach it.`}
          {a.workers && " Drafts each fix and runs its tests on worker Sprites, each deleted after its run."}
        </p>
      )}
      {a.problems.map((p) => (
        <p key={p.name} className="console-problem" role="status">
          <strong>
            {p.name} {p.status === "missing" ? "is not connected" : "is failing"}.
          </strong>{" "}
          {p.detail && sentence(p.detail)} {p.effect} {!pub && <Link to="/settings#connections">Check again in Settings</Link>}
        </p>
      ))}
      <div className="console-now">
        <h2>Now</h2>
        {running.length === 0 && a.paused && (
          <p className="console-idle">
            The agent is paused: it reads nothing and applies nothing on its own.
            {!pub && (
              <>
                {" "}
                Updates you start still run. <Link to="/settings#agent">Resume it in Settings</Link>
              </>
            )}
          </p>
        )}
        {running.length === 0 && !a.paused && (
          <p className="console-idle">
            {a.busy.length > 0
              ? `Busy ${a.busy.join(" and ")}.`
              : `Nothing running. Omnidelta reads every source again ${a.nextCheck ? until(a.nextCheck, now) : "when it next wakes"}.`}
          </p>
        )}
        {running.length > 0 && (
          <div className="now-runs">
            {running.map((b) => (
              <NowRun key={b.card.id} b={b} now={now} />
            ))}
          </div>
        )}
      </div>
    </section>
  );
}

/**
 * The agent's work as one line, left to right, from what it watches to what
 * it shipped; from the changes on, each stage holds fewer than the one before.
 * Pulses run along it while the agent works.
 */
export function AgentMap({ a, live }: { a: Agent; live: boolean }) {
  const pub = usePublicView();
  const { you, your } = useWho();
  const w = a.week;
  const judge = judgeName(a.decider);
  const nodes = [
    { n: a.sources, label: "Sources watched", who: "Changelogs, releases, advisories, end-of-life dates" },
    { n: w.read, label: "Release notes read", who: "Claude reads each one and quotes it" },
    {
      n: w.compared,
      label: "Changes checked",
      who: a.meaning.on
        ? `Against ${your} code, by name and by meaning in Pinecone`
        : `Against ${your} code, by the names and versions they give`,
    },
    {
      n: w.judged,
      label: judge ? `Judged by ${judge}` : "Judged",
      who: judge === "Claude" ? "Claude stands in for Jev: each with a probability" : `Each with a probability, the unsure ones left to ${you}`,
    },
    {
      n: w.byName + w.byMeaning,
      label: `Found in ${your} code`,
      who: a.meaning.on ? `${num(w.byName)} by name, ${num(w.byMeaning)} by meaning` : "With the file and line they touch",
    },
    { n: w.drafted, label: "Fixes drafted", who: "On worker Sprites, tested before and after" },
    { n: w.merged, label: "Merged", who: "Only once the tests pass" },
    { n: w.deployed, label: "Deployed", who: "To Fly.io" },
  ];
  return (
    <section className="map" aria-labelledby="map-title">
      <div className="map-head">
        <h2 id="map-title">The agent's week, end to end</h2>
        {!pub && <Link to="/flow">See each app's flow</Link>}
      </div>
      <ol className={live ? "map-line is-live" : "map-line"}>
        {nodes.map((x) => (
          <li key={x.label} className="map-node">
            <Flaps n={x.n} label={x.label} />
            <span className="map-who">{x.who}</span>
          </li>
        ))}
      </ol>
    </section>
  );
}

/** The departure board of updates, each with what changed, and the agent's log beside it. */
export function Departures({ rows, log, now, onOpen }: { rows: BoardItem[]; log: Activity[]; now: Date; onOpen: (b: BoardItem) => void }) {
  const pub = usePublicView();
  const manyApps = appsIn(rows) > 1;
  const prs = rows.some((b) => b.card.work?.prNumber);
  return (
    <section className="departures" aria-label="Updates and the agent's log">
      <div className="dep-board">
        <div className="dep-head">
          <h2>Updates</h2>
          {!pub && <Link to="/updates">Open the board</Link>}
        </div>
        {rows.length === 0 ? (
          <p className="dep-empty">No update yet. Each one the agent finds appears here with its status.</p>
        ) : (
          <table className="dep-table">
            <thead>
              <tr>
                <th scope="col">Time</th>
                {manyApps && (
                  <th scope="col" className="dep-app">
                    App
                  </th>
                )}
                <th scope="col" className="dep-update">
                  Update
                </th>
                <th scope="col">Status</th>
                {prs && (
                  <th scope="col" className="dep-pr">
                    PR
                  </th>
                )}
              </tr>
            </thead>
            <tbody>
              {rows.map((b) => {
                const s = departureStatus(b);
                const w = b.card.work;
                return (
                  <tr key={b.card.id} onClick={() => onOpen(b)}>
                    <td className="dep-time">{clock(movedAt(b), now)}</td>
                    {manyApps && <td className="dep-app">{b.app.workspace.repo}</td>}
                    <td className="dep-update">
                      <button type="button" className="dep-open" onClick={() => onOpen(b)}>
                        {b.item.lead.name} <span className="dep-change">{changeText(b.item.lead)}</span>
                      </button>
                      <span className="dep-title">{shortTitle(b.card.title, b.item.lead.name)}</span>
                    </td>
                    <td>
                      <span className="dep-status" data-tone={s.tone}>
                        {s.word}
                      </span>
                    </td>
                    {prs && (
                      <td className="dep-pr">
                        {w?.prNumber && w.prUrl ? (
                          <a href={w.prUrl} target="_blank" rel="noreferrer" onClick={(e) => e.stopPropagation()}>
                            #{w.prNumber}
                          </a>
                        ) : w?.prNumber ? (
                          `#${w.prNumber}`
                        ) : (
                          ""
                        )}
                      </td>
                    )}
                  </tr>
                );
              })}
            </tbody>
          </table>
        )}
      </div>
      <div className="dep-log">
        <div className="dep-head">
          <h2>Log</h2>
          {!pub && <Link to="/activity">All of it</Link>}
        </div>
        {log.length === 0 ? (
          <p className="dep-empty">Nothing yet. Entries appear as the agent reads, drafts, merges and deploys.</p>
        ) : (
          <ol>
            {log.slice(0, 9).map((x, i) => {
              const t = activityText(x);
              const link = activityLink(x);
              return (
                <li key={i} data-tone={t.tone}>
                  <time dateTime={x.at}>{clock(x.at, now)}</time>
                  <span className="log-text">
                    {t.text}
                    {link && (
                      <>
                        {" "}
                        <a href={link.url} target="_blank" rel="noreferrer">
                          {link.label}
                        </a>
                      </>
                    )}
                  </span>
                </li>
              );
            })}
          </ol>
        )}
      </div>
    </section>
  );
}

/**
 * The agent at work: what it did this week, what waits for you, what it
 * is doing now, its week end to end, and its departure board and log. The
 * page is live: events refresh it, and the timers count while you watch.
 */
export function AgentPage() {
  const agent = useAgent();
  const board = useBoardUpdates();
  const activity = useActivity();
  const meta = useMeta();
  const actions = useUpdateActions();
  const now = useNow(1000);
  const groups = board.data?.apps ?? [];
  const running = runningItems(groups);
  // What waits for you, as the Updates page sorts and counts it.
  const asking = waitingItems(triage(groups));
  const a = agent.data;
  const selected = findItem(groups, actions.openId);
  const verdicts = new Map((meta.data?.verdicts ?? []).map((v) => [v.key, v.label]));
  const open = (b: BoardItem) => actions.open(b.card.id);

  return (
    <div className="page page-agent">
      {agent.isError && <ErrorState title="The agent could not be read" error={agent.error} onRetry={() => void agent.refetch()} />}
      {!a && !agent.isError && <Skeleton lines={4} label="Loading the agent" />}
      {a && a.apps === 0 && (
        <EmptyState title="Omnidelta watches no app yet">
          <p>
            Turn on Watch for an app, and it finds what the app depends on and reads every change. <Link to="/apps">Choose apps</Link>
          </p>
        </EmptyState>
      )}
      {a && a.apps > 0 && (
        <>
          <Briefing a={a} asking={asking} onOpen={open} />
          <Console a={a} running={running} now={now} />
          <AgentMap a={a} live={running.length > 0 || a.busy.length > 0} />
          <Departures rows={departures(groups, 9)} log={activity.data ?? []} now={now} onOpen={open} />
        </>
      )}

      {selected && (
        <UpdateSheet
          item={selected.item}
          ws={selected.g.workspace}
          deploy={selected.g.deploy}
          verdicts={verdicts}
          beside={false}
          busy={[selected.item.lead, ...selected.item.more].some((x) => x.card.id === actions.busyCard)}
          onClose={actions.close}
          onAct={(cardId, x) => actions.run(selected.updates.get(cardId) ?? selected.item.lead, x)}
        />
      )}
      <Toast message={actions.toast} />
    </div>
  );
}
