import { Link } from "react-router";
import { useWorkspaces } from "../api/queries";
import { AddRepoDialog } from "../components/AddRepoDialog";
import { EmptyState, ErrorState, Skeleton } from "../components/States";
import { formatDate } from "../lib/format";

type Tone = "plain" | "breaking" | "dated" | "security";

const toneClass: Record<Tone, string> = {
  plain: "num",
  breaking: "num strong verdict-breaking",
  dated: "num strong verdict-act_by_date",
  security: "num strong",
};

/** A count that recedes when it is zero, so the numbers that need action stand out. */
function Count({ n, tone = "plain" }: { n: number; tone?: Tone }) {
  return <td className={n === 0 ? "num muted" : toneClass[tone]}>{n}</td>;
}

export function ReposPage() {
  const list = useWorkspaces();
  return (
    <div className="page page-narrow">
      <div className="page-head page-head-row">
        <div className="page-head">
          <h1>Repos</h1>
          <p className="meta">Each repo has its own board. Counts are open cards.</p>
        </div>
        <AddRepoDialog />
      </div>
      {list.isPending && <Skeleton lines={3} label="Loading repos" />}
      {list.isError && <ErrorState title="The repos did not load" error={list.error} onRetry={() => void list.refetch()} />}
      {list.data && list.data.length === 0 && (
        <EmptyState title="Watch your first repo">
          <p>Omnidelta maps what the code depends on, finds each dependency's changelogs and advisories, and shows the changes that touch your code.</p>
          <AddRepoDialog label="Watch a repo" />
        </EmptyState>
      )}
      {list.data && list.data.length > 0 && (
        <div className="scroll">
          <table className="list">
            <thead>
              <tr>
                <th scope="col">Repo</th>
                <th scope="col" className="num">Open</th>
                <th scope="col" className="num">Breaking</th>
                <th scope="col" className="num">Act by date</th>
                <th scope="col" className="num">Security</th>
                <th scope="col">Added</th>
              </tr>
            </thead>
            <tbody>
              {list.data.map(({ workspace: ws, open, breaking, dated, security }) => (
                <tr key={ws.id}>
                  <td className="primary">
                    <Link to={`/w/${ws.id}`}>
                      {ws.owner}/{ws.repo}
                    </Link>
                    {ws.reportOnly && <span className="muted"> Report only</span>}
                  </td>
                  <Count n={open} />
                  <Count n={breaking} tone="breaking" />
                  <Count n={dated} tone="dated" />
                  <Count n={security} tone="security" />
                  <td className="muted">{formatDate(ws.createdAt)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}
