import { useMemo, useState } from "react";
import type { AppUpdates } from "../../api/api.gen";
import type { StackItem } from "../../api/model.gen";
import { flowLayout, flowSize, linkPath, type FlowDep } from "../../lib/flow";
import { itemState } from "../../lib/updates";
import { Flaps } from "../Flaps";

/** What a dependency's node says beside its name: where its most pressing update stands, or that it has none. */
function depState(d: FlowDep): string {
  const own = d.items.length > 0 ? d.items : d.shared;
  const first = own[0];
  if (!first) return d.covered ? "Up to date" : "No source found";
  const label = itemState(first.item).label;
  return own.length > 1 ? `${label}, and ${own.length - 1} more` : label;
}

/**
 * An app's stack flow: its sources at the left, its dependencies in the
 * middle, and the stages of its updates at the right, joined by lines.
 * It is live: the page's data refreshes on Omnidelta's events, and the
 * line of an update being drafted or tested runs while it does. Pointing
 * at, or focusing, a node lights its lines; a dependency with an update
 * opens it.
 */
export function StackFlow({
  stack,
  group,
  onOpen,
}: {
  stack: StackItem[];
  group: AppUpdates | undefined;
  onOpen: (cardId: number) => void;
}) {
  const f = useMemo(() => flowLayout(stack, group), [stack, group]);
  const [focus, setFocus] = useState<string | null>(null);
  const s = flowSize;
  const lit = (id: string) => focus === null || focus === id || f.links.some((l) => l.ends.includes(focus) && l.ends.includes(id));
  const hover = (id: string) => ({
    onMouseEnter: () => setFocus(id),
    onMouseLeave: () => setFocus(null),
    onFocus: () => setFocus(id),
    onBlur: () => setFocus(null),
  });

  return (
    <div className="flow-scroll">
      <div className={focus ? "flow has-focus" : "flow"} style={{ width: f.width, height: f.height }}>
        <svg className="flow-links" width={f.width} height={f.height} viewBox={`0 0 ${f.width} ${f.height}`} aria-hidden="true">
          {f.links.map((l) => {
            const on = focus !== null && l.ends.includes(focus);
            const cls = ["flow-link", `flow-link-${l.kind}`, l.unsure && "is-unsure", l.live && "is-live", on && "is-lit"]
              .filter(Boolean)
              .join(" ");
            return <path key={l.id} d={linkPath(l)} className={cls} data-tone={l.tone} />;
          })}
        </svg>

        <p className="flow-colhead" style={{ left: f.x.source, width: s.sourceWidth }}>
          Where changes come from
        </p>
        <p className="flow-colhead" style={{ left: f.x.dep, width: s.depWidth }}>
          What it depends on
        </p>
        <p className="flow-colhead" style={{ left: f.x.stage, width: s.stageWidth }}>
          Where its updates are
        </p>

        {f.heads.map((h) => (
          <p key={h.label} className="flow-group" style={{ left: f.x.dep, top: h.y, width: s.depWidth }}>
            {h.label}
          </p>
        ))}

        {f.sources.map((src) => (
          <a
            key={src.id}
            href={src.url}
            target="_blank"
            rel="noreferrer"
            className={["flow-node flow-source", src.unsure && "is-unsure", lit(src.id) && "is-lit"].filter(Boolean).join(" ")}
            style={{ left: f.x.source, top: src.y, width: s.sourceWidth, height: s.node }}
            title={src.unsure ? `${src.title}: Jev was not sure this source is official` : src.title}
            {...hover(src.id)}
          >
            <span className="flow-title">{src.title}</span>
            <span className="flow-detail">{src.host}</span>
          </a>
        ))}

        {f.deps.map((d) => {
          const first = d.items[0] ?? d.shared[0];
          const cls = ["flow-node flow-dep", !d.covered && "is-uncovered", lit(d.id) && "is-lit"].filter(Boolean).join(" ");
          const body = (
            <>
              <span className="flow-title">
                {d.item.label}
                {d.item.version && <span className="flow-version">{d.item.version}</span>}
              </span>
              <span className="flow-detail">{depState(d)}</span>
            </>
          );
          const style = { left: f.x.dep, top: d.y, width: s.depWidth, height: s.node };
          return first ? (
            <button
              key={d.id}
              type="button"
              className={cls}
              data-tone={d.tone}
              style={style}
              onClick={() => onOpen(first.card.id)}
              {...hover(d.id)}
            >
              {body}
            </button>
          ) : (
            <div key={d.id} className={cls} style={style} tabIndex={0} {...hover(d.id)}>
              {body}
            </div>
          );
        })}

        {f.stages.map((st) => {
          const id = `stage:${st.key}`;
          return (
            <div
              key={st.key}
              className={["flow-node flow-stage", st.live && "is-live", lit(id) && "is-lit"].filter(Boolean).join(" ")}
              style={{ left: f.x.stage, top: st.y, width: s.stageWidth, height: s.stage }}
              tabIndex={0}
              {...hover(id)}
            >
              <Flaps n={st.count} label={st.label} accent={st.key === "needs_you" && st.count > 0} />
            </div>
          );
        })}
      </div>
    </div>
  );
}
