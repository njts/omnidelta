import * as Dialog from "@radix-ui/react-dialog";
import type { Card, Column, Evidence, Finding, Workspace } from "../../api/model.gen";
import { dueText, location, percent, sourceName } from "../../lib/format";
import { blobURL } from "../../lib/stack";
import { Path } from "../Path";
import type { Labels } from "./CardView";
import { Highlight } from "./Highlight";


/** Every verdict's probability, as the decider gave them, chosen one first in weight. */
function Probabilities({ card, labels }: { card: Card; labels: Labels }) {
  const probs = card.probabilities;
  if (!probs) return null;
  const rows = [...labels.verdicts.keys()].filter((k) => k in probs);
  return (
    <table className="probs">
      <caption className="visually-hidden">Probability of each verdict</caption>
      <tbody>
        {rows.map((k) => {
          const p = probs[k] ?? 0;
          return (
            <tr key={k} className={k === card.verdict ? "probs-chosen" : undefined}>
              <th scope="row">{labels.verdicts.get(k) ?? k}</th>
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

/** Lines of code, each linked to the repo at that line. */
function CodeLines({ ws, lines }: { ws: Workspace; lines: Evidence[] }) {
  return (
    <div className="evidence detail-evidence">
      {lines.map((e) => (
        <p key={`${e.file ?? ""}:${e.line ?? 0}`}>
          <a className="loc" href={blobURL(ws, e.file ?? "", e.line)} target="_blank" rel="noreferrer">
            <Path text={location(e)} />
          </a>
          {e.snippet && (
            <code>
              <Highlight text={e.snippet} match={e.highlight} />
            </code>
          )}
        </p>
      ))}
    </div>
  );
}

/** Text with `backticked` names set as code, as advisories write them. */
function InlineCode({ text }: { text: string }) {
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
function Findings({ card, ws }: { card: Card; ws: Workspace }) {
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

/** What the link to a card's source opens. */
function sourceAction(card: Card): string {
  if (card.findings?.length) return "Open the advisories";
  if (card.sourceUrl.startsWith("https://endoflife.date/")) return "Open the release dates";
  return "Read the announcement";
}

/** A card in full: the verdict and how sure it is, the lines of code it touches, and the source's own words. */
/** The fix: drafting it, the draft pull request and its tests, or why it failed. */
function Fix({ card, ws, onMove, onRetry }: { card: Card; ws: Workspace; onMove: (to: Column) => void; onRetry: () => void }) {
  const w = card.work;
  if (ws.reportOnly) {
    return (
      <section className="detail-section" aria-labelledby="detail-fix">
        <h3 id="detail-fix">Fix</h3>
        <p className="detail-line">
          Report only. You do not own this repo, so Omnidelta drafts no fix and posts nothing to it: no pull requests, issues or
          comments.
        </p>
      </section>
    );
  }
  return (
    <section className="detail-section" aria-labelledby="detail-fix">
      <h3 id="detail-fix">Fix</h3>
      {!w && (
        <div className="detail-line">
          <p>
            Omnidelta drafts the change on a fix worker, runs the tests on a separate worker before and after it, and opens a draft
            pull request. It never merges.
          </p>
          <button type="button" className="btn detail-cta" onClick={() => onMove("do_it")}>
            Draft the fix
          </button>
        </div>
      )}
      {w?.state === "running" && (
        <p className="detail-line looking" role="status">
          {w.step}
        </p>
      )}
      {w?.state === "failed" && (
        <div className="detail-line" role="alert">
          <p>
            <span className="verdict verdict-breaking">Could not draft the fix.</span> {w.error}
          </p>
          <button type="button" className="btn-quiet detail-cta" onClick={onRetry}>
            Try again
          </button>
        </div>
      )}
      {w?.state === "done" && w.prState !== "closed" && (
        <p className="detail-line">
          {w.prUrl && (
            <a href={w.prUrl} target="_blank" rel="noreferrer">
              {w.prState === "merged" ? "Pull request" : "Draft pull request"} #{w.prNumber}
            </a>
          )}
          {w.prState === "merged" ? " was merged, so the card moved to Done. " : ". "}
          {w.step} {w.tests}
        </p>
      )}
      {w?.state === "done" && w.prState === "closed" && (
        <div className="detail-line">
          <p>
            <a href={w.prUrl} target="_blank" rel="noreferrer">
              Pull request #{w.prNumber}
            </a>{" "}
            was closed without merging. Draft the fix again, or move the card to Dismissed.
          </p>
          <button type="button" className="btn-quiet detail-cta" onClick={onRetry}>
            Draft the fix again
          </button>
        </div>
      )}
    </section>
  );
}

export function CardDetail({
  card,
  ws,
  labels,
  onClose,
  onMove,
  onRetry,
}: {
  card: Card;
  ws: Workspace;
  labels: Labels;
  onClose: () => void;
  onMove: (to: Column) => void;
  onRetry: () => void;
}) {
  const findings = card.findings ?? [];
  // A security card's findings carry their own lines and words; what is
  // left is where the version in use is set.
  const shownInFindings = new Set(findings.flatMap((f) => (f.evidence ?? []).map((e) => location(e))));
  const code = card.evidence.filter((e) => e.file && !shownInFindings.has(location(e)));
  const quotes = findings.length > 0 ? [] : card.evidence.filter((e) => e.quote);
  const judge = card.decidedBy?.startsWith("jev") ? "Jev" : "The decider";
  return (
    <Dialog.Root open onOpenChange={(open) => !open && onClose()}>
      <Dialog.Portal>
        <Dialog.Overlay className="overlay" />
        <Dialog.Content
          className="dialog detail"
          onOpenAutoFocus={(e) => {
            // Start at the top, so the first Tab reaches the first link,
            // rather than on whichever control comes first.
            e.preventDefault();
            (e.currentTarget as HTMLElement).querySelector<HTMLElement>(".detail-title")?.focus();
          }}
        >
          <p className="detail-kind">{labels.kinds.get(card.kind) ?? card.kind}</p>
          <Dialog.Title className="detail-title" tabIndex={-1}>
            {card.title}
          </Dialog.Title>
          {card.summary && card.summary !== card.title ? (
            // A security card's advisories below say what its summary does.
            <Dialog.Description className={findings.length > 0 ? "visually-hidden" : "detail-summary"}>{card.summary}</Dialog.Description>
          ) : (
            <Dialog.Description className="visually-hidden">The evidence and verdict for this change.</Dialog.Description>
          )}

          <section className="detail-section" aria-labelledby="detail-verdict">
            <h3 id="detail-verdict">Verdict</h3>
            <p className="detail-line">
              <span className={`verdict verdict-${card.verdict}`}>{labels.verdicts.get(card.verdict) ?? card.verdict}</span>{" "}
              {judge} is {percent(card.confidence)} sure.
              {card.deadline && <span className="card-note"> {dueText(card.deadline)}.</span>}
            </p>
            <Probabilities card={card} labels={labels} />
            {card.decidedBy && <p className="item-note">Judged by {card.decidedBy}. Below 67%, a card waits in Needs you for your call.</p>}
          </section>

          {findings.length > 0 && <Findings card={card} ws={ws} />}

          <Fix card={card} ws={ws} onMove={onMove} onRetry={onRetry} />

          {code.length > 0 && (
            <section className="detail-section" aria-labelledby="detail-code">
              <h3 id="detail-code">{findings.length > 0 ? "Where the version is set" : "In your code"}</h3>
              <CodeLines ws={ws} lines={code} />
            </section>
          )}

          {quotes.length > 0 && (
            <section className="detail-section" aria-labelledby="detail-source">
              <h3 id="detail-source">What the source says</h3>
              {quotes.map((e, i) => (
                <blockquote key={i} className="quote">
                  <p>
                    <InlineCode text={e.quote ?? ""} />
                  </p>
                  {e.url && (
                    <cite>
                      <a href={e.url} target="_blank" rel="noreferrer">
                        <Path text={sourceName(e.url)} />
                      </a>
                    </cite>
                  )}
                </blockquote>
              ))}
            </section>
          )}

          <div className="dialog-actions detail-actions">
            {card.sourceUrl && (
              <a className="link-button" href={card.sourceUrl} target="_blank" rel="noreferrer">
                {sourceAction(card)}
              </a>
            )}
            <Dialog.Close asChild>
              <button type="button" className="btn-quiet">
                Close
              </button>
            </Dialog.Close>
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
