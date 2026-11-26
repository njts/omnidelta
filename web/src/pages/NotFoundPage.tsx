import { Link } from "react-router";
import { EmptyState } from "../components/States";

export function NotFoundPage() {
  return (
    <div className="page">
      <EmptyState title="Not found">
        <p>
          Nothing lives at this address. <Link to="/">Back to the agent</Link>
        </p>
      </EmptyState>
    </div>
  );
}
