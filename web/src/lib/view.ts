import { useState } from "react";

/** How updates are shown: a to-do list sorted by what each asks of you, or a board of columns by status. */
export type UpdatesView = "list" | "board";

// A new key since the list became the default, so a board chosen before then does not hide it.
const key = "omnidelta.updates-show";

function read(): UpdatesView {
  try {
    return localStorage.getItem(key) === "board" ? "board" : "list";
  } catch {
    return "list"; // storage blocked: the default, every time
  }
}

/** The view this browser chose last; the list until someone picks the board. */
export function useUpdatesView(): [UpdatesView, (v: UpdatesView) => void] {
  const [view, setView] = useState<UpdatesView>(read);
  const choose = (v: UpdatesView) => {
    setView(v);
    try {
      localStorage.setItem(key, v);
    } catch {
      // kept for this page only
    }
  };
  return [view, choose];
}
