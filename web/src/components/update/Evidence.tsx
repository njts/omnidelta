import type { Card, Evidence, Finding, Workspace } from "../../api/model.gen";
import { location, percent } from "../../lib/format";
import { blobURL } from "../../lib/stack";
import { Highlight } from "../Highlight";
import { Path } from "../Path";

/** Every verdict's probability, as the decider gave them, chosen one first in weight. */
export function Probabilities({ card, verdicts }: { card: Card; verdicts: Map<string, string> }) {
  const probs = card.probabilities;
  if (!probs) return null;
  const rows = [...verdicts.keys()].filter((k) => k in probs);
  return (
    <table className="probs">
      <caption className="visually-hidden">Probability of each verdict</caption>
      <tbody>
        {rows.map((k) => {
          const p = probs[k] ?? 0;
          return (
            <tr key={k} className={k === card.verdict ? "probs-chosen" : undefined}>
              <th scope="row">{verdicts.get(k) ?? k}</th>
              <td className="probs-bar" aria-hidden="true">
                <span style={{ width: `${Math.max(p * 100, 0.5)}%` }} />
              </td>
              <td className="num">{percent(p)}</td>
            </tr>
          );
        })}
      </tbody>
    </table>
  );
}

// Each advisory's answer, within a group that already names it: shown with
// how sure Jev is, except for unclear ones, which have no answer to show.
const reachLabels: Record<Finding["reach"], string> = {
  reachable: "Reachable",
  not_reachable: "Not reachable",
  unclear: "Unclear",
};

const severityLabels: Record<string, string> = { critical: "Critical", high: "High", medium: "Medium", low: "Low" };

/** Lines of code as blocks: the file, linked to the repo at that line, then the line itself, numbered. */
export function CodeLines({ ws, lines }: { ws: Workspace; lines: Evidence[] }) {
  return (
    <div className="code-list">
      {lines.map((e) => (
        <figure key={`${e.file ?? ""}:${e.line ?? 0}`} className="code-block">
          <figcaption className="code-head">
            <a href={blobURL(ws, e.file ?? "", e.line)} target="_blank" rel="noreferrer" title="Open on GitHub">
              <Path text={location(e)} />
            </a>
            {e.found === "meaning" && (
              <span className="code-found" title={`Closeness ${e.score?.toFixed(2) ?? "unknown"}, as Pinecone measures it`}>
                Found by meaning
              </span>
            )}
          </figcaption>
          {e.snippet && (
            <div className="code-line">
              <span className="code-gutter">{e.line ?? ""}</span>
              <code className="code-text">
                <Highlight text={e.snippet} match={e.highlight} />
              </code>
            </div>
          )}
        </figure>
      ))}
    </div>
  );
}

// A Markdown link in a quote, [text](https://…): its text is what the source says.
const mdLink = /\[([^\]\n]+)\]\((?:https?:\/\/|\/)[^)\s]*\)/g;

/** Text with `backticked` names set as code, as advisories write them, and Markdown links as their text. */
export function InlineCode({ text: raw }: { text: string }) {
  const text = raw.replace(mdLink, "$1");
  const parts = text.split("`");
  if (parts.length < 3 || parts.length % 2 === 0) return <>{text}</>;
  return <>{parts.map((p, i) => (i % 2 === 1 ? <code key={i} className="inline-code">{p}</code> : p))}</>;
}

/** One advisory: its id, how severe, whether the code reaches it and where, and the version that fixes it. */
function FindingRow({ f, ws }: { f: Finding; ws: Workspace }) {
  const cve = f.aliases?.find((a) => a.startsWith("CVE-"));
  // A search that found nothing explains a "not reachable"; with nothing to
  // search for, the group says so once.
  const note = f.search?.startsWith("Searched") ? f.search : "";
  return (
    <li className="finding">
      <p className="finding-head">
        <a className="finding-id" href={f.url} target="_blank" rel="noreferrer">
          {f.id}
        </a>
        {cve && <span className="card-note">{cve}</span>}
        <span className="finding-sev">{f.severity ? `${severityLabels[f.severity] ?? f.severity} severity` : "Severity not rated"}</span>
        {f.reach !== "unclear" && (
          <span className={`reach reach-${f.reach}`}>
            {reachLabels[f.reach]}
            {f.reachP > 0 && <span className="card-note"> {percent(f.reachP)}</span>}
          </span>
        )}
        <span className="card-note finding-fixed">{f.fixed ? `Fixed in ${f.fixed}` : "No fixed version yet"}</span>
      </p>
      <p className="finding-summary">
        <InlineCode text={f.summary} />
      </p>
      {f.evidence?.length ? <CodeLines ws={ws} lines={f.evidence} /> : note && <p className="item-note">{note}</p>}
    </li>
  );
}

const findingGroups: { reach: Finding["reach"]; label: string; hint: string; open: boolean }[] = [
  { reach: "reachable", label: "reachable", hint: "The code uses what these name.", open: true },
  { reach: "unclear", label: "unclear", hint: "They name nothing to search the code for, or the lines found do not settle it.", open: true },
  { reach: "not_reachable", label: "not reachable", hint: "The code does not use what these name.", open: false },
];

/** A security card's advisories in three groups: reachable, unclear, and folded away, not reachable. */
export function Findings({ card, ws }: { card: Card; ws: Workspace }) {
  const all = card.findings ?? [];
  const groups = findingGroups.map((g) => ({ ...g, items: all.filter((f) => f.reach === g.reach) })).filter((g) => g.items.length > 0);
  return (
    <section className="detail-section" aria-labelledby="detail-findings">
      <h3 id="detail-findings">{all.length === 1 ? "1 advisory" : `${all.length} advisories`} for this version</h3>
      {groups.map((g) => (
        <details key={g.reach} className="findings-group" open={g.open || groups.length === 1}>
          <summary>
            <span className={`reach reach-${g.reach}`}>
              {g.items.length} {g.label}
            </span>
            <span className="card-note">{g.hint}</span>
          </summary>
          <ul className="findings">
            {g.items.map((f) => (
              <FindingRow key={f.id} f={f} ws={ws} />
            ))}
          </ul>
        </details>
      ))}
      <p className="item-note">
        Whether the code reaches an advisory is judged from the lines that use what it names. Below 67%, the answer shows as unclear.
      </p>
    </section>
  );
}

