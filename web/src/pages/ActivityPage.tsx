import { Link } from "react-router";
import type { Activity } from "../api/model.gen";
import { useActivity } from "../api/queries";
import { EmptyState, ErrorState } from "../components/States";
import { activityDetail, activityLink, activityText, dayLabel } from "../lib/updates";
import { RowsSkeleton } from "./UpdatesPage";

function time(iso: string): string {
  return new Date(iso).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
}

/** What Omnidelta did, newest first, by day. */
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
      {days.map((d) => (
        <section key={d.label} className="act-day" aria-label={d.label}>
          <h2>{d.label}</h2>
          <ol className="timeline">
            {d.items.map((a, i) => {
              const t = activityText(a);
              const [owner, repo] = a.app.split("/");
              const detail = activityDetail(a);
              const link = activityLink(a);
              return (
                <li key={i} className={`tl-item tl-${t.tone}`}>
                  <time className="tl-time" dateTime={a.at} title={new Date(a.at).toLocaleString()}>
                    {time(a.at)}
                  </time>
                  <span className="tl-mark" aria-hidden="true" />
                  <span className="tl-body">
                    <span className="tl-text">
                      <Link to={`/apps/${owner}/${repo}`} className="act-app">
                        {repo}
                      </Link>{" "}
                      {t.text}
                    </span>
                    {(detail || link) && (
                      <span className="tl-detail">
                        {detail}
                        {detail && link && " "}
                        {link && (
                          <a href={link.url} target="_blank" rel="noreferrer" className="tl-link">
                            {link.label}
                          </a>
                        )}
                      </span>
                    )}
                  </span>
                </li>
              );
            })}
          </ol>
        </section>
      ))}
    </div>
  );
}
