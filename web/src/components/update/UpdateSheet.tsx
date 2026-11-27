import * as Dialog from "@radix-ui/react-dialog";
import { ExternalLink, GitPullRequest } from "lucide-react";
import { useEffect } from "react";
import type { Deploy, Workspace } from "../../api/model.gen";
import { location, percent, sourceName } from "../../lib/format";
import { changeText, itemState, runSteps, shortTitle, sureText, type UpdateItem } from "../../lib/updates";
import { Monogram } from "../Monogram";
import { Path } from "../Path";
import { Status } from "../Status";
import { CodeLines, Findings, InlineCode, Probabilities } from "./Evidence";

const maxLines = 5;

// What each verdict says about the change, as a phrase after "this".
const verdictPhrase: Record<string, string> = {
  breaking: "breaks your code",
  act_by_date: "has a deadline",
  worth_implementing: "is worth doing",
  ignore: "does not affect your code",
};
const maxQuotes = 3;

/**
 * One update in full, beside the list: what to do first, then the
 * source's own words, the lines it touches, how sure the judgment is, and
 * the fix. Its address carries the update, so it can be linked to.
 */
export function UpdateSheet({
  item,
  ws,
  deploy,
  verdicts,
  busy,
  beside = true,
  readOnly = false,
  onClose,
  onAct,
}: {
  item: UpdateItem;
  ws: Workspace;
  deploy?: Deploy | undefined;
  verdicts: Map<string, string>;
  busy: boolean;
  beside?: boolean; // the page makes room for it, rather than the sheet covering the page's right side
  readOnly?: boolean; // the public page: no action, whatever the update's state
  onClose: () => void;
  onAct: (cardId: number, action: "update" | "skip" | "retry" | "restore") => void;
}) {
  const u = item.lead;
  const st = itemState(item);
  const c = st.card;
  const others = [item.lead, ...item.more].filter((x) => x.card.id !== c.id);
  const lines = c.evidence.filter((e) => e.file);
  const byMeaning = lines.find((e) => e.found === "meaning");
  const quotes = c.evidence.filter((e) => e.quote).slice(0, maxQuotes);
  const verdict = verdictPhrase[c.verdict] ?? (verdicts.get(c.verdict) ?? c.verdict).toLowerCase();
  const sure = c.confidence >= 0.67;
  const w = c.work;
  const canAct = !ws.reportOnly && !readOnly;
  const steps = runSteps(c, ws.autoUpdate, ws.flyApp ? (deploy?.cardId === c.id ? deploy : undefined) : undefined);
  // Beside the list, not over it: the page makes room while it is open.
  // The board needs its width, so there the sheet covers its right side.
  useEffect(() => {
    if (!beside) return;
    document.body.classList.add("sheet-open");
    return () => document.body.classList.remove("sheet-open");
  }, [beside]);
  return (
    <Dialog.Root open modal={false} onOpenChange={(open) => !open && onClose()}>
      <Dialog.Portal>
        <Dialog.Content className="sheet" aria-describedby={undefined} onInteractOutside={(e) => e.preventDefault()}>
          <header className="sheet-head">
            <p className="sheet-app">
              <Monogram name={ws.repo} theirs={ws.reportOnly} />
              {ws.owner}/{ws.repo}
            </p>
            <Dialog.Title className="sheet-title">
              {u.name} {changeText(u) && <span className="u-change">{changeText(u)}</span>}
            </Dialog.Title>
            <Dialog.Close className="btn-link sheet-close">Close</Dialog.Close>
          </header>

          <section className="sheet-lead" aria-label="What to do">
            <Status tone={st.tone}>{st.label}</Status>
            <p className="sheet-sentence">{shortTitle(c.title, u.name)}</p>
            <p className="sheet-sure">
              {sure
                ? `Jev judged that this ${verdict}: ${sureText(c.confidence).toLowerCase()}.`
                : `Jev thinks this ${verdict}, but is not sure (${percent(c.confidence)}), so it ${w ? "waited" : "waits"} for you.`}
            </p>
            {canAct && (
              <div className="sheet-actions">
                {st.action === "update" && (
                  <button type="button" className="btn" onClick={() => onAct(c.id, "update")} disabled={busy}>
                    Update
                  </button>
                )}
                {st.action === "retry" && (
                  <button type="button" className="btn" onClick={() => onAct(c.id, "retry")} disabled={busy}>
                    Try again
                  </button>
                )}
                {st.action === "review" && w?.prUrl && (
                  <a className="btn" href={w.prUrl} target="_blank" rel="noreferrer">
                    <GitPullRequest className="icon" aria-hidden="true" strokeWidth={1.75} />
                    Review the pull request
                  </a>
                )}
                {c.column !== "dismissed" && c.column !== "done" && w?.state !== "running" && (
                  <button type="button" className="btn-link" onClick={() => onAct(c.id, "skip")} disabled={busy}>
                    Skip this update
                  </button>
                )}
                {c.column === "dismissed" && (
                  <button type="button" className="btn-link" onClick={() => onAct(c.id, "restore")} disabled={busy}>
                    Bring it back
                  </button>
                )}
              </div>
            )}
            {ws.reportOnly && <p className="sheet-note">Report only: Omnidelta never writes to a repo you do not own.</p>}
          </section>

          {w && (
            <section className="sheet-section" aria-labelledby="sheet-fix">
              <h3 id="sheet-fix">The fix</h3>
              <ol className="steps" aria-live="polite">
                {steps.map((s) => (
                  <li key={s.name} className={`step step-${s.state}`}>
                    <span className="step-mark" aria-hidden="true" />
                    <span className="step-name">
                      {s.name}
                      <span className="visually-hidden">: {s.state}</span>
                    </span>
                    {s.detail && (
                      <span className="step-detail">
                        {s.href ? (
                          <a href={s.href} target="_blank" rel="noreferrer">
                            {s.detail}
                          </a>
                        ) : (
                          s.detail
                        )}
                      </span>
                    )}
                  </li>
                ))}
              </ol>
            </section>
          )}

          {quotes.length > 0 && (
            <section className="sheet-section" aria-labelledby="sheet-source">
              <h3 id="sheet-source">What the source says</h3>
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

          {c.findings?.length ? (
            <Findings card={c} ws={ws} />
          ) : (
            lines.length > 0 && (
              <section className="sheet-section" aria-labelledby="sheet-code">
                <h3 id="sheet-code">Where it touches your code</h3>
                {byMeaning && (
                  <p className="sheet-note found-note">
                    No line names this change. Pinecone found this code by meaning
                    {byMeaning.score ? ` (closeness ${byMeaning.score.toFixed(2)})` : ""}, and Jev is {percent(byMeaning.touch ?? 0)} sure it
                    uses what changed.
                  </p>
                )}
                <CodeLines ws={ws} lines={lines.slice(0, maxLines)} />
                {lines.length > maxLines && <p className="sheet-note">And {lines.length - maxLines} more lines.</p>}
              </section>
            )
          )}

          {others.length > 0 && (
            <section className="sheet-section" aria-labelledby="sheet-also">
              <h3 id="sheet-also">Also in this upgrade</h3>
              <ul className="sheet-also">
                {others.map((o) => {
                  const q = o.card.evidence.find((e) => e.quote);
                  const line = o.card.evidence.find((e) => e.file);
                  return (
                    <li key={o.card.id}>
                      <p className="sheet-also-title">{o.card.title}</p>
                      {q?.quote && (
                        <p className="sheet-note">
                          <InlineCode text={q.quote.length > 240 ? `${q.quote.slice(0, 240)}…` : q.quote} />
                        </p>
                      )}
                      {line && <p className="sheet-note sheet-loc">{location(line)}</p>}
                    </li>
                  );
                })}
              </ul>
              <p className="sheet-note">Updating handles every change in one pull request.</p>
            </section>
          )}

          {c.probabilities && (
            <details className="sheet-more" open>
              <summary>How sure Jev is about each verdict</summary>
              <Probabilities card={c} verdicts={verdicts} />
              {c.decidedBy && <p className="sheet-note">Judged by {c.decidedBy}. Below 67%, an update waits for you.</p>}
            </details>
          )}

          {c.sourceUrl && (
            <p className="sheet-foot">
              <a href={c.sourceUrl} target="_blank" rel="noreferrer">
                Open the source <ExternalLink className="icon" aria-hidden="true" strokeWidth={1.75} />
              </a>
            </p>
          )}
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
