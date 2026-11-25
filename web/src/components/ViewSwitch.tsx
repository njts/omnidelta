import type { UpdatesView } from "../lib/view";

// Small glyphs drawn on a 12 px grid: three rows, or three columns of cards.
function ListIcon() {
  return (
    <svg className="view-icon" viewBox="0 0 12 12" aria-hidden="true">
      <rect x="0" y="1" width="12" height="2" />
      <rect x="0" y="5" width="12" height="2" />
      <rect x="0" y="9" width="12" height="2" />
    </svg>
  );
}

function BoardIcon() {
  return (
    <svg className="view-icon" viewBox="0 0 12 12" aria-hidden="true">
      <rect x="0" y="0" width="3" height="12" />
      <rect x="4.5" y="0" width="3" height="8" />
      <rect x="9" y="0" width="3" height="10" />
    </svg>
  );
}

/** List or Board: two pressed buttons, like the other filters. The choice is kept in this browser. */
export function ViewSwitch({ view, onChange }: { view: UpdatesView; onChange: (v: UpdatesView) => void }) {
  return (
    <div className="segmented view-switch" role="group" aria-label="Show updates as">
      <button type="button" aria-pressed={view === "list"} onClick={() => onChange("list")}>
        <ListIcon />
        List
      </button>
      <button type="button" aria-pressed={view === "board"} onClick={() => onChange("board")}>
        <BoardIcon />
        Board
      </button>
    </div>
  );
}
