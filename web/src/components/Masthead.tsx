import { Link, NavLink } from "react-router";
import type { LiveState } from "../api/live";
import { Mark } from "./Mark";

const liveText: Record<LiveState, string> = {
  connecting: "Connecting",
  live: "Live",
  paused: "Paused",
  offline: "Offline: changes show after a reload",
};

export function Masthead({ live }: { live: LiveState }) {
  return (
    <header className="masthead">
      <Link className="brand" to="/">
        <Mark />
        <span>Omnidelta</span>
      </Link>
      <nav aria-label="Main">
        <NavLink to="/" end>
          Updates
        </NavLink>
        <NavLink to="/apps">Apps</NavLink>
        <NavLink to="/activity">Activity</NavLink>
        <NavLink to="/settings">Settings</NavLink>
      </nav>
      <p className="live" data-state={live} role="status">
        {liveText[live]}
      </p>
    </header>
  );
}
