import { useState } from "react";
import { Link } from "react-router";
import { ApiError } from "../api/client";
import { useLive } from "../api/queries";
import { Mark } from "../components/Mark";
import { EmptyState, ErrorState, Skeleton } from "../components/States";
import { findItem } from "../components/update/actions";
import { UpdateSheet } from "../components/update/UpdateSheet";
import { departures, runningItems } from "../lib/agent";
import type { BoardItem } from "../lib/board";
import { useNow } from "../lib/clock";
import { repoURL } from "../lib/docs";
import { PublicView } from "../lib/public";
import { triage, waitingItems } from "../lib/triage";
import { AgentMap, Briefing, Console, Departures } from "./AgentPage";

// The verdicts as the details name them: the public page has no API to ask.
const verdicts = new Map([
  ["breaking", "Breaking"],
  ["act_by_date", "Act by date"],
  ["worth_implementing", "Worth implementing"],
  ["ignore", "Ignore"],
]);

const hhmm = (iso: string) => new Date(iso).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", hour12: false });
const andList = (names: string[]) => (names.length < 2 ? names.join("") : `${names.slice(0, -1).join(", ")} and ${names.at(-1)}`);

/**
 * The public page: the agent at work on the apps its owner chose, read
 * only, as the agent last wrote it. On its own Sprite it reads /live.json;
 * in the app, /api/live shows the owner what the page shows.
 */
export function LivePage({ source }: { source: "/live.json" | "/api/live" }) {
  const live = useLive(source);
  const now = useNow(1000);
  const [openId, setOpenId] = useState(0);
  const data = live.data;
  const groups = data?.apps ?? [];
  const asking = waitingItems(triage(groups));
  const running = runningItems(groups);
  const selected = findItem(groups, openId);
  const open = (b: BoardItem) => setOpenId(b.card.id);
  const isPublic = source === "/live.json";
  const names = groups.map((g) => g.workspace.repo);
  const nothing = live.error instanceof ApiError && live.error.status === 404;

  const body = (
    <div className="page page-agent live-page">
      {!isPublic && (
        <p className="live-preview">
          This is what the public page shows, as it is now. <Link to="/settings#public-page">Choose its apps in Settings</Link>
        </p>
      )}
      {live.isPending && <Skeleton lines={4} label="Loading the page" />}
      {nothing && (
        <EmptyState title="Nothing is published yet">
          <p>The agent writes this page after its next check.</p>
        </EmptyState>
      )}
      {live.isError && !nothing && <ErrorState title="The page could not be read" error={live.error} onRetry={() => void live.refetch()} />}
      {data && groups.length === 0 && (
        <EmptyState title="No app is shown">
          <p>{isPublic ? "Its owner shows no app here yet." : "Choose the apps the public page shows in Settings."}</p>
        </EmptyState>
      )}
      {data && groups.length > 0 && (
        <>
          <p className="live-intro">
            Omnidelta at work on {andList(names)}, live and read only: what it read, what it found in the code, and what it fixed.
            Updated {hhmm(data.at)}.
          </p>
          <Briefing a={data.agent} asking={asking} onOpen={open} />
          <Console a={data.agent} running={running} now={now} />
          <AgentMap a={data.agent} live={running.length > 0} />
          <Departures rows={departures(groups, 9)} log={data.log} now={now} onOpen={open} />
        </>
      )}
      {selected && (
        <UpdateSheet
          item={selected.item}
          ws={selected.g.workspace}
          deploy={selected.g.deploy}
          verdicts={verdicts}
          beside={false}
          readOnly
          busy={false}
          onClose={() => setOpenId(0)}
          onAct={() => undefined}
        />
      )}
    </div>
  );

  if (!isPublic) return <PublicView.Provider value>{body}</PublicView.Provider>;
  return (
    <PublicView.Provider value>
      <header className="masthead live-head">
        <Link className="brand" to="/">
          <Mark />
          <span>Omnidelta</span>
        </Link>
        <p className="live-label">Live</p>
        <a className="live-own" href={`${repoURL}#install`}>
          Set up your own
        </a>
      </header>
      <main id="main" tabIndex={-1}>
        {body}
      </main>
      <footer className="live-foot">
        <p>
          Omnidelta keeps the apps you built up to date: it reads every change your dependencies publish, finds the lines each one
          touches, and fixes, tests and deploys the ones that matter. This page shows the apps its owner chose; every other repo,
          every credential and the words of every failure stay private. <a href={repoURL}>Omnidelta on GitHub</a>
        </p>
      </footer>
    </PublicView.Provider>
  );
}
