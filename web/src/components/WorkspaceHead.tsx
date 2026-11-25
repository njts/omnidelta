import type { ReactNode } from "react";
import { NavLink } from "react-router";
import type { Workspace } from "../api/model.gen";

/** The repo's name, its GitHub link, an optional action, and the Board and Stack tabs. */
export function WorkspaceHead({ id, ws, action }: { id: number; ws: Workspace | undefined; action?: ReactNode }) {
  const name = ws ? `${ws.owner}/${ws.repo}` : "";
  return (
    <header className="ws-head">
      <div className="ws-title">
        <h1>{name || " "}</h1>
        <p className="meta">{ws ? <a href={`https://github.com/${name}`}>github.com/{name}</a> : " "}</p>
      </div>
      {action && <div className="ws-action">{action}</div>}
      <nav className="tabs" aria-label={name ? `${name} views` : "Repo views"}>
        <NavLink to={`/w/${id}`} end>
          Board
        </NavLink>
        <NavLink to={`/w/${id}/stack`}>Stack</NavLink>
      </nav>
    </header>
  );
}
