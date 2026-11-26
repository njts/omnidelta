import { Children, useState, type ReactNode } from "react";
import { Link, useParams } from "react-router";
import type { Card, Evidence, StackItem, Workspace } from "../api/model.gen";
import { useBoard, useMeta, useStack } from "../api/queries";
import { ErrorState, Skeleton } from "../components/States";
import { Highlight } from "../components/Highlight";
import { Path } from "../components/Path";
import { WorkspaceHead } from "../components/WorkspaceHead";
import { dueText, formatDate, location, percent, sourceName } from "../lib/format";
import { reportSections, type Vulnerability } from "../lib/report";
import { blobURL, shortSha, versionText } from "../lib/stack";
import { summary } from "../lib/summary";

const severityLabels: Record<string, string> = { critical: "Critical", high: "High", medium: "Medium", low: "Low" };

const coverageLabels: Record<string, string> = {
  watched: "Watched",
  looking: "Looking for sources",
  unsure: "Sources unsure",
  not_found: "No source found",
};

/** One line of code a card points at, linked to the repo at that line. */
function CodeLine({ ws, e }: { ws: Workspace; e: Evidence }) {
  return (
    <p className="report-code">
      <a href={blobURL(ws, e.file ?? "", e.line)}>
        <Path text={location(e)} />
      </a>
      {e.snippet && (
        <code>
          <Highlight text={e.snippet} match={e.highlight} />
        </code>
      )}
    </p>
  );
}

/** A card as a report entry: the verdict and how sure, the title, the first line of code and the source. */
function Entry({ card, ws, verdicts, kinds }: { card: Card; ws: Workspace; verdicts: Map<string, string>; kinds: Map<string, string> }) {
  const code = card.evidence.find((e) => e.file);
  return (
    <li className="report-item">
      <p className="report-item-head">
        <span className={`verdict verdict-${card.verdict}`}>{verdicts.get(card.verdict) ?? card.verdict}</span>
        <span className="card-note">{percent(card.confidence)} sure</span>
        <span className="card-note">{kinds.get(card.kind) ?? card.kind}</span>
        {card.deadline && <span className="card-note">{dueText(card.deadline)}</span>}
      </p>
      <h3 className="report-item-title">{card.title}</h3>
      {code && <CodeLine ws={ws} e={code} />}
      {card.sourceUrl && (
        <p className="report-source">
          <a href={card.sourceUrl}>
            <Path text={sourceName(card.sourceUrl)} />
          </a>
        </p>
      )}
    </li>
  );
}

/** A library's advisories: the ones the code reaches, each with its first line, then counts of the rest. */
function VulnEntry({ v, ws }: { v: Vulnerability; ws: Workspace }) {
  const { card, reached, unclear, unreached } = v;
  const rest = [unclear > 0 && `${unclear} unclear`, unreached > 0 && `${unreached} not reachable`].filter(Boolean).join(", ");
  return (
    <li className="report-item">
      <p className="report-item-head">
        {card.severity && <span className="strong">{severityLabels[card.severity] ?? card.severity} severity</span>}
        <span className={reached.length > 0 ? "reach reach-reachable" : "card-note"}>
          {reached.length > 0 ? `${reached.length} reachable` : "None reachable"}
        </span>
        {rest && <span className="card-note">{rest}</span>}
      </p>
      <h3 className="report-item-title">{card.title}</h3>
      {reached.length > 0 && (
        <ul className="report-findings">
          {reached.map((f) => (
            <li key={f.id}>
              <p className="report-finding">
                <a className="finding-id" href={f.url}>
                  {f.id}
                </a>{" "}
                <span className="card-note">{f.severity ? severityLabels[f.severity] : "Not rated"}</span> {f.summary}
              </p>
              {f.evidence?.[0] && <CodeLine ws={ws} e={f.evidence[0]} />}
            </li>
          ))}
        </ul>
      )}
    </li>
  );
}

function Section({
  id,
  title,
  count,
  empty,
  fold,
  children,
}: {
  id: string;
  title: string;
  count: number;
  empty: string;
  fold?: number; // past this many, the rest wait behind a button on screen; a printed report has them all
  children: ReactNode;
}) {
  const [all, setAll] = useState(false);
  const list = Children.toArray(children);
  const shown = fold !== undefined && !all ? list.slice(0, fold) : list;
  const rest = list.slice(shown.length);
  return (
    <section className="report-section" aria-labelledby={id}>
      <h2 id={id}>
        {title} <span className="report-count">{count}</span>
      </h2>
      {count === 0 ? (
        <p className="report-empty">{empty}</p>
      ) : (
        <>
          <ol className="report-list">{shown}</ol>
          {rest.length > 0 && (
            <>
              <ol className="report-list report-rest" hidden>
                {rest}
              </ol>
              <button type="button" className="btn-quiet btn-small report-all" onClick={() => setAll(true)}>
                Show all {list.length}
              </button>
            </>
          )}
        </>
      )}
    </section>
  );
}

/** The confirmed dependencies, with where each one's changes are read from. */
function Dependencies({ items, kinds }: { items: StackItem[]; kinds: Map<string, string> }) {
  const confirmed = items.filter((it) => it.state === "confirmed");
  const watched = confirmed.filter((it) => it.coverage === "watched").length;
  return (
    <section className="report-section" aria-labelledby="report-deps">
      <h2 id="report-deps">
        Dependencies <span className="report-count">{confirmed.length}</span>
      </h2>
      <p className="report-empty">
        {watched} of {confirmed.length} are watched from their own changelogs, release notes or advisories.
      </p>
      {confirmed.length > 0 && (
        <div className="scroll">
          <table className="list report-deps">
            <thead>
              <tr>
                <th scope="col">Dependency</th>
                <th scope="col">Kind</th>
                <th scope="col">Version</th>
                <th scope="col">Sources</th>
              </tr>
            </thead>
            <tbody>
              {confirmed.map((it) => (
                <tr key={it.id}>
                  <td className="primary">{it.label || it.name}</td>
                  <td className="muted">{kinds.get(it.kind) ?? it.kind}</td>
                  <td className="mono">{versionText(it)}</td>
                  <td className={it.coverage === "watched" ? "" : "muted"}>{coverageLabels[it.coverage ?? ""] ?? "Not looked for"}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}

export function ReportPage({ workspaceId, embedded }: { workspaceId?: number; embedded?: boolean } = {}) {
  const params = useParams();
  const id = workspaceId ?? Number(params.id);
  const board = useBoard(id);
  const stack = useStack(id);
  const meta = useMeta();
  const ws = board.data?.workspace ?? stack.data?.workspace;
  const verdicts = new Map((meta.data?.verdicts ?? []).map((v) => [v.key, v.label]));
  const kinds = new Map((meta.data?.kinds ?? []).map((k) => [k.key, k.label]));
  const itemKinds = new Map((meta.data?.itemKinds ?? []).map((k) => [k.key, k.label]));
  const print = (
    <button type="button" className="btn-quiet" onClick={() => window.print()}>
      Print
    </button>
  );

  return (
    <div className={embedded ? "embedded report" : "page report"}>
      {embedded ? ws && board.data && <div className="embedded-actions">{print}</div> : <WorkspaceHead id={id} ws={ws} action={ws && board.data ? print : undefined} />}
      {(board.isPending || stack.isPending) && <Skeleton lines={8} label="Loading the report" />}
      {board.isError && <ErrorState title="The report did not load" error={board.error} onRetry={() => void board.refetch()} />}
      {ws && board.data && stack.data && <Report ws={ws} {...{ verdicts, kinds, itemKinds }} board={board.data} items={stack.data.items} />}
    </div>
  );
}

function Report({
  ws,
  board,
  items,
  verdicts,
  kinds,
  itemKinds,
}: {
  ws: Workspace;
  board: NonNullable<ReturnType<typeof useBoard>["data"]>;
  items: StackItem[];
  verdicts: Map<string, string>;
  kinds: Map<string, string>;
  itemKinds: Map<string, string>;
}) {
  const s = reportSections(board);
  const judged = board.columns.flatMap((c) => c.cards).find((c) => c.decidedBy)?.decidedBy;
  if (!ws.confirmedAt) {
    return (
      <div className="report-body">
        <p className="report-lead">
          Nothing to report yet. <Link to={`/w/${ws.id}/stack`}>Confirm the stack</Link> and Omnidelta reads each dependency's sources.
        </p>
      </div>
    );
  }
  return (
    <article className="report-body">
      <header className="report-head">
        <p className="meta">
          As of {formatDate(new Date().toISOString())}
          {ws.commitSha && <>, from commit {shortSha(ws.commitSha)}</>}.
          {ws.reportOnly && " Report only: nothing was written to the repo."}
        </p>
        <p className="report-lead">{summary(board)}</p>
      </header>

      <Section id="report-now" title="Act now" count={s.actNow.length} empty="Nothing breaks the code, and no date to act by is set.">
        {s.actNow.map((c) => (
          <Entry key={c.id} card={c} ws={ws} verdicts={verdicts} kinds={kinds} />
        ))}
      </Section>

      <Section id="report-vulns" title="Known vulnerabilities" count={s.vulnerabilities.length} empty="No library in use has a known vulnerability.">
        {s.vulnerabilities.map((v) => (
          <VulnEntry key={v.card.id} v={v} ws={ws} />
        ))}
      </Section>

      <Section id="report-you" title="Waiting for your call" count={s.needsYou.length} empty="Every open change was judged with confidence." fold={10}>
        {s.needsYou.map((c) => (
          <Entry key={c.id} card={c} ws={ws} verdicts={verdicts} kinds={kinds} />
        ))}
      </Section>

      <Section id="report-worth" title="Worth doing" count={s.worthDoing.length} empty="Nothing else is worth doing now." fold={10}>
        {s.worthDoing.map((c) => (
          <Entry key={c.id} card={c} ws={ws} verdicts={verdicts} kinds={kinds} />
        ))}
      </Section>

      <Dependencies items={items} kinds={itemKinds} />

      <footer className="report-foot">
        <p>
          Every line of code is at commit {shortSha(ws.commitSha) || "HEAD"} of {ws.owner}/{ws.repo}; every quote is from the
          dependency's own source or a vulnerability database.
          {judged && ` Verdicts and reachability were judged by ${judged}.`} Changes judged with confidence not to matter, and closed ones, are left out.
        </p>
      </footer>
    </article>
  );
}
