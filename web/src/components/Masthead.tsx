import { BookOpen, Search } from "lucide-react";
import { Link, NavLink } from "react-router";
import type { LiveState } from "../api/live";
import { useUpdates } from "../api/queries";
import { attentionCount } from "../lib/updates";
import { Mark } from "./Mark";

const liveText: Record<LiveState, string> = {
  connecting: "Connecting",
  live: "Live",
  paused: "Paused",
  offline: "Offline: changes show after a reload",
};

// The few places used every day; Flow, the week and the rest are a search or a link away.
const places: { to: string; label: string }[] = [
  { to: "/", label: "Home" },
  { to: "/updates", label: "Updates" },
  { to: "/apps", label: "Apps" },
  { to: "/activity", label: "Activity" },
  { to: "/settings", label: "Settings" },
];

// The shortcut as this computer writes it.
const searchKey = typeof navigator !== "undefined" && /Mac|iPhone|iPad/.test(navigator.userAgent) ? "⌘K" : "Ctrl K";

/** The name, the places, search, and whether the page is live. Updates counts what asks for you. */
export function Masthead({ live, onSearch }: { live: LiveState; onSearch: () => void }) {
  const updates = useUpdates();
  const waiting = updates.data ? attentionCount(updates.data.apps) : 0;
  return (
    <header className="masthead">
      <Link className="brand" to="/">
        <Mark />
        <span>Omnidelta</span>
      </Link>
      <nav aria-label="Main">
        {places.map(({ to, label }) => (
          <NavLink key={to} to={to} end={to === "/"}>
            {label}
            {to === "/updates" && waiting > 0 && (
              <span className="nav-count">
                {waiting}
                <span className="visually-hidden"> ask for you</span>
              </span>
            )}
          </NavLink>
        ))}
      </nav>
      <Link className="masthead-docs" to="/docs">
        <BookOpen className="icon" aria-hidden="true" strokeWidth={1.75} />
        Docs
      </Link>
      <button type="button" className="masthead-search" onClick={onSearch} aria-keyshortcuts="Meta+K Control+K">
        <Search className="icon" aria-hidden="true" strokeWidth={1.75} />
        Search <kbd>{searchKey}</kbd>
      </button>
      <p className="live" data-state={live} role="status">
        {liveText[live]}
      </p>
    </header>
  );
}
