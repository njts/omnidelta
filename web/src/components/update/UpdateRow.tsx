import type { Workspace } from "../../api/model.gen";
import { changeText, itemState, shortTitle, type UpdateItem } from "../../lib/updates";
import { Status } from "../Status";
import { InlineCode } from "./Evidence";

/**
 * One update as a row of at most two lines: what and which versions, the
 * status in a word, and the one thing to do. The rest of it waits in the
 * details, which the row opens.
 */
export function UpdateRow({
  item,
  ws,
  busy,
  open = false,
  onOpen,
  onAct,
}: {
  item: UpdateItem;
  ws: Workspace;
  busy: boolean;
  open?: boolean;
  onOpen: () => void;
  onAct: (cardId: number, action: "update" | "retry") => void;
}) {
  const u = item.lead;
  const st = itemState(item);
  const change = changeText(u);
  let action = null;
  if (ws.reportOnly) {
    action = null;
  } else if (st.action === "update") {
    action = (
      <button type="button" className="btn-quiet btn-small" onClick={() => onAct(u.card.id, "update")} disabled={busy}>
        Update
      </button>
    );
  } else if (st.action === "retry") {
    action = (
      <button type="button" className="btn-quiet btn-small" onClick={() => onAct(st.card.id, "retry")} disabled={busy}>
        Try again
      </button>
    );
  } else if (st.action === "review" && st.card.work?.prUrl) {
    action = (
      <a className="btn-quiet btn-small" href={st.card.work.prUrl} target="_blank" rel="noreferrer">
        Review
      </a>
    );
  }
  return (
    <li className={open ? "u-row is-open" : "u-row"} aria-current={open || undefined} data-tone={st.tone}>
      <button type="button" className="u-open" onClick={onOpen} aria-label={`${u.name}${change ? ` ${change}` : ""}: ${st.label}. Details`}>
        <span className="u-what">
          <span className="u-name">{u.name}</span>
          {change && <span className="u-change">{change}</span>}
        </span>
        <span className="u-title">
          {item.more.length > 0 && <span className="u-more">{item.more.length + 1} changes. </span>}
          <InlineCode text={shortTitle(u.card.title, u.name)} />
        </span>
      </button>
      <span className="u-status">
        <Status tone={st.tone}>{st.label}</Status>
        {st.step && <span className="u-step">{st.step}</span>}
      </span>
      <span className="u-action">{action}</span>
    </li>
  );
}
