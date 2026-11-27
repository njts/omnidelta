import { CircleCheck, CirclePause, LoaderCircle, TriangleExclamationPoint } from "lucide-react";
import { Link } from "react-router";
import { useAgent, useBoardUpdates, useMeta } from "../api/queries";
import { FlapField } from "../components/FlapField";
import { Flaps } from "../components/Flaps";
import { KindIcon } from "../components/KindIcon";
import { EmptyState, ErrorState, Skeleton } from "../components/States";
import { Toast } from "../components/Toast";
import { findItem, useUpdateActions } from "../components/update/actions";
import { UpdateSheet } from "../components/update/UpdateSheet";
import { askingItems, runningItems } from "../lib/agent";
import type { BoardItem } from "../lib/board";
import { until, useNow } from "../lib/clock";
import { percent } from "../lib/format";
import { changeText, itemState, shortTitle } from "../lib/updates";

// How many decisions the home shows; the rest wait on Updates.
const shown = 3;

const hhmm = (iso: string) => new Date(iso).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", hour12: false });

/** One decision: what changed, how sure Omnidelta is, and the one thing to press. */
function Decision({ b, busy, onOpen, onUpdate }: { b: BoardItem; busy: boolean; onOpen: () => void; onUpdate: () => void }) {
  const st = itemState(b.item);
  const lead = b.item.lead;
  const pr = st.card.work?.prUrl;
  const label = st.label === "Not sure" && st.card.confidence ? `Not sure, ${percent(st.card.confidence)}` : st.label;
  return (
    <li className="home-card" data-tone={st.tone}>
      <button type="button" className="home-card-main" onClick={onOpen}>
        <span className="home-card-name">
          <KindIcon kind={lead.card.kind} />
          <strong>{lead.name}</strong>
          {changeText(lead) && <span className="home-card-change">{changeText(lead)}</span>}
        </span>
        <span className="home-card-why">{shortTitle(st.card.title, lead.name)}</span>
      </button>
      <span className="home-badge" data-tone={st.tone}>
        {label}
      </span>
      {st.action === "review" && pr ? (
        <a className="btn-quiet btn-small" href={pr} target="_blank" rel="noreferrer">
          Review
        </a>
      ) : st.action === "update" || st.action === "retry" ? (
        <button type="button" className="btn btn-small" onClick={onUpdate} disabled={busy}>
          {st.action === "retry" ? "Try again" : "Update"}
        </button>
      ) : (
        <button type="button" className="btn-quiet btn-small" onClick={onOpen}>
          Open
        </button>
      )}
    </li>
  );
}

/**
 * Home: how things stand in one line, the few decisions that are yours,
 * and what was done for you. Everything else is a click away.
 */
export function HomePage() {
  const agent = useAgent();
  const board = useBoardUpdates();
  const meta = useMeta();
  const actions = useUpdateActions();
  const now = useNow(30_000);
  const groups = (board.data?.apps ?? []).filter((g) => !g.workspace.reportOnly);
  const asking = askingItems(groups);
  const running = runningItems(groups);
  const a = agent.data;
  const selected = findItem(board.data?.apps ?? [], actions.openId);
  const verdicts = new Map((meta.data?.verdicts ?? []).map((v) => [v.key, v.label]));
  const problem = a?.problems[0];
  const apps = new Set(groups.map((g) => g.workspace.id)).size || a?.apps || 0;

  let tone = "ok";
  let word = "watching";
  let Icon = CircleCheck;
  let title = `Your ${apps === 1 ? "app is" : `${apps} apps are`} looked after`;
  let sub = a?.lastCheck ? `Last check ${hhmm(a.lastCheck)}.${a.nextCheck ? ` Next ${until(a.nextCheck, now)}.` : ""}` : "The first check is under way.";
  if (problem) {
    tone = "attention";
    word = "needs you";
    Icon = TriangleExclamationPoint;
    title = `${problem.name} needs you`;
    sub = problem.effect || problem.detail;
  } else if (a?.paused) {
    tone = "quiet";
    word = "paused";
    Icon = CirclePause;
    title = "Omnidelta is paused";
    sub = "It reads nothing and changes nothing on its own.";
  } else if (running.length > 0) {
    tone = "working";
    word = "working";
    Icon = LoaderCircle;
    title = `Updating ${running[0]?.item.lead.name ?? ""}${running.length > 1 ? ` and ${running.length - 1} more` : ""}`;
    sub = running[0]?.card.work?.step || "Drafting and testing the change on a worker Sprite.";
  }

  return (
    <div className="page home">
      {agent.isError && <ErrorState title="Omnidelta could not be reached" error={agent.error} onRetry={() => void agent.refetch()} />}
      {!a && !agent.isError && <Skeleton lines={3} label="Loading" />}
      {a && a.apps === 0 && (
        <EmptyState title="No app is watched yet">
          <p>
            Turn on Watch for an app and Omnidelta starts looking after it. <Link to="/apps">Choose apps</Link>
          </p>
        </EmptyState>
      )}
      {a && a.apps > 0 && (
        <>
          {/* The agent's state on a small board: the flaps turn, settle, and keep turning only while it works. */}
          <section className="home-status" data-tone={tone} aria-live="polite">
            <FlapField
              word={word}
              className="home-board-field"
              at={0.33}
              size={0.46}
              settle={tone === "working" ? 0 : 1400}
              turnMs={tone === "working" ? 60 : 70}
              changed={tone === "working" ? 0.06 : 0.02}
            />
            <span className="home-mark" aria-hidden="true">
              <Icon strokeWidth={1.75} />
            </span>
            <div className="home-status-text">
              <h1 className="home-title">{title}</h1>
              <p className="home-sub">
                {sub}
                {problem && (
                  <>
                    {" "}
                    <Link to="/settings#connections">Open Settings</Link>
                  </>
                )}
                {a.paused && !problem && (
                  <>
                    {" "}
                    <Link to="/settings#agent">Resume</Link>
                  </>
                )}
              </p>
            </div>
          </section>

          <section className="home-section" aria-labelledby="home-decide">
            <div className="home-head">
              <h2 id="home-decide">{asking.length === 0 ? "Nothing to decide" : "Waiting for you"}</h2>
              {asking.length > shown && <Link to="/updates">See all {asking.length}</Link>}
            </div>
            {asking.length === 0 ? (
              <p className="home-empty">Omnidelta has everything else in hand.</p>
            ) : (
              <ol className="home-cards">
                {asking.slice(0, shown).map((b) => (
                  <Decision
                    key={b.card.id}
                    b={b}
                    busy={b.card.id === actions.busyCard}
                    onOpen={() => actions.open(b.card.id)}
                    onUpdate={() => actions.run(b.item.lead, "update")}
                  />
                ))}
              </ol>
            )}
          </section>

          <section className="home-section" aria-labelledby="home-done">
            <div className="home-head">
              <h2 id="home-done">Done for you this week</h2>
              <Link to="/week">The whole week</Link>
            </div>
            <div className="home-done">
              <Flaps n={a.week.read} label="Release notes read" />
              <Flaps n={a.week.drafted} label="Fixes drafted" />
              <Flaps n={a.week.merged} label="Merged" />
              <Flaps n={a.week.deployed} label="Deployed" />
            </div>
          </section>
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
