import { useState } from "react";

/** How updates are shown: a list grouped by app, or a board of columns by status. */
export type UpdatesView = "list" | "board";

// A new key since the board became the default, so a list chosen before then does not hide it.
const key = "omnidelta.updates-view";

function read(): UpdatesView {
  try {
    return localStorage.getItem(key) === "list" ? "list" : "board";
  } catch {
    return "board"; // storage blocked: the default, every time
  }
}

/** The view this browser chose last; the board until someone picks the list. */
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
