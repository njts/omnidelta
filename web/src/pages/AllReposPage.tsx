import { Link } from "react-router";
import { useAttention, useMeta } from "../api/queries";
import { EmptyState, ErrorState, Skeleton } from "../components/States";
import { formatDate, percent } from "../lib/format";

export function AllReposPage() {
  const list = useAttention();
  const meta = useMeta();
  const label = (group: "kinds" | "verdicts" | "columns", key: string) =>
    meta.data?.[group].find((l) => l.key === key)?.label ?? key;

  return (
    <div className="page">
      <div className="page-head">
        <h1>All repos</h1>
        <p className="meta">Breaking, dated and security items across every watched repo, soonest first.</p>
      </div>
      {list.isPending && <Skeleton lines={4} label="Loading items" />}
      {list.isError && <ErrorState title="The list did not load" error={list.error} onRetry={() => void list.refetch()} />}
      {list.data && list.data.length === 0 && <EmptyState title="Nothing breaking, dated or security-related right now" />}
      {list.data && list.data.length > 0 && (
        <div className="scroll">
          <table className="list">
            <thead>
              <tr>
                <th scope="col">By</th>
                <th scope="col">Change</th>
                <th scope="col">Repo</th>
                <th scope="col">Kind</th>
                <th scope="col">Verdict</th>
                <th scope="col" className="num">
                  Confidence
                </th>
                <th scope="col">Column</th>
              </tr>
            </thead>
            <tbody>
              {list.data.map(({ card, workspace }) => (
                <tr key={card.id}>
                  {card.deadline ? (
                    <td>{formatDate(card.deadline)}</td>
                  ) : (
                    <td className="muted">
                      <span aria-hidden="true">–</span>
                      <span className="visually-hidden">No date</span>
                    </td>
                  )}
                  <td className="primary">
                    <Link to={`/w/${card.workspaceId}`}>{card.title}</Link>
                  </td>
                  <td className="muted">{workspace}</td>
                  <td>
                    {label("kinds", card.kind)}
                    {card.severity ? `, ${card.severity}` : ""}
                  </td>
                  <td className={`verdict verdict-${card.verdict}`}>{label("verdicts", card.verdict)}</td>
                  <td className="num">{percent(card.confidence)}</td>
                  <td>{label("columns", card.column)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}
