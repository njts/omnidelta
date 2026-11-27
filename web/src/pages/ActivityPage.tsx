import { CircleX, ExternalLink, GitMerge, GitPullRequest, Rocket, ScanSearch, type LucideIcon } from "lucide-react";
import { Link } from "react-router";
import type { Activity } from "../api/model.gen";
import { useActivity } from "../api/queries";
import { Chip } from "../components/Chip";
import { Fold } from "../components/Fold";
import { EmptyState, ErrorState } from "../components/States";
import { activityChip, activityDetail, activityLink, activityText, dayLabel } from "../lib/updates";
import { RowsSkeleton } from "./UpdatesPage";

const hhmm = (iso: string) => new Date(iso).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", hour12: false });

// Each kind of entry as an icon, beside the words that say it.
const icons: Record<Activity["kind"], LucideIcon> = {
  found: ScanSearch,
  drafted: GitPullRequest,
  merged: GitMerge,
  deployed: Rocket,
  failed: CircleX,
};

/** One entry: when, what, for which app; how the tests went on a tag; and its pull request. */
function Entry({ a }: { a: Activity }) {
  const t = activityText(a);
  const [owner, repo] = a.app.split("/");
  const chip = activityChip(a);
  const link = activityLink(a);
  const Icon = icons[a.kind];
  // A tag already says how the tests went; a failure's reason is worth its line.
  const detail = chip ? "" : activityDetail(a);
  return (
    <li className={`f-row al-row tl-${t.tone}`}>
      <time className="al-time" dateTime={a.at} title={new Date(a.at).toLocaleString()}>
        {hhmm(a.at)}
      </time>
      <Icon className="icon al-icon" aria-hidden="true" strokeWidth={1.75} />
      <span className="f-open">
        <span className="al-text">
          {t.text}{" "}
          <Link to={`/apps/${owner}/${repo}`} className="f-app">
            {repo}
          </Link>
        </span>
        {detail && <span className="f-title">{detail}</span>}
      </span>
      <span className="f-chip">{chip && <Chip tone={chip.tone}>{chip.label}</Chip>}</span>
      <span className="al-link">
        {link && (
          <a href={link.url} target="_blank" rel="noreferrer">
            {link.label.replace("Pull request ", "")}
            <ExternalLink className="icon icon-after" aria-hidden="true" strokeWidth={1.75} />
          </a>
        )}
      </span>
    </li>
  );
}

/** What Omnidelta did, newest first, by day: today and yesterday open, older days folded. */
export function ActivityPage() {
  const activity = useActivity();
  const days: { label: string; items: Activity[] }[] = [];
  for (const a of activity.data ?? []) {
    const label = dayLabel(a.at);
    const last = days[days.length - 1];
    if (last && last.label === label) last.items.push(a);
    else days.push({ label, items: [a] });
  }
  return (
    <div className="page page-narrow">
      <div className="page-head">
        <h1>Activity</h1>
        <p className="lead">What Omnidelta did for your apps, newest first.</p>
      </div>
      {activity.isPending && <RowsSkeleton rows={6} />}
      {activity.isError && <ErrorState title="The activity did not load" error={activity.error} onRetry={() => void activity.refetch()} />}
      {activity.data && activity.data.length === 0 && (
        <EmptyState title="Nothing yet">
          <p>
            Once an app is watched, what Omnidelta finds and does shows here. <Link to="/apps">Choose apps</Link>
          </p>
        </EmptyState>
      )}
      <div className="focus">
        {days.map((d, i) => (
          <Fold key={d.label} title={d.label} count={d.items.length} open={i < 2}>
            <ol className="f-list">
              {d.items.map((a, j) => (
                <Entry key={j} a={a} />
              ))}
            </ol>
          </Fold>
        ))}
      </div>
    </div>
  );
}
