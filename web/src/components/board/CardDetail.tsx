import * as Dialog from "@radix-ui/react-dialog";
import type { Card, Workspace } from "../../api/model.gen";
import { dueText, location, percent } from "../../lib/format";
import { blobURL } from "../../lib/stack";
import { Path } from "../Path";
import type { Labels } from "./CardView";
import { Highlight } from "./Highlight";

/** Where a quote was published, short enough to read: host and path. */
function sourceName(u: string): string {
  try {
    const url = new URL(u);
    return (url.hostname.replace(/^www\./, "") + url.pathname).replace(/\/$/, "");
  } catch {
    return u;
  }
}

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

/** A card in full: the verdict and how sure it is, the lines of code it touches, and the source's own words. */
export function CardDetail({ card, ws, labels, onClose }: { card: Card; ws: Workspace; labels: Labels; onClose: () => void }) {
  const code = card.evidence.filter((e) => e.file);
  const quotes = card.evidence.filter((e) => e.quote);
  const judge = card.decidedBy?.startsWith("jev") ? "Jev" : "The decider";
  return (
    <Dialog.Root open onOpenChange={(open) => !open && onClose()}>
      <Dialog.Portal>
        <Dialog.Overlay className="overlay" />
        <Dialog.Content className="dialog detail">
          <p className="detail-kind">{labels.kinds.get(card.kind) ?? card.kind}</p>
          <Dialog.Title className="detail-title">{card.title}</Dialog.Title>
          {card.summary && card.summary !== card.title ? (
            <Dialog.Description className="detail-summary">{card.summary}</Dialog.Description>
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

          {code.length > 0 && (
            <section className="detail-section" aria-labelledby="detail-code">
              <h3 id="detail-code">In your code</h3>
              <div className="evidence detail-evidence">
                {code.map((e) => (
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
            </section>
          )}

          {quotes.length > 0 && (
            <section className="detail-section" aria-labelledby="detail-source">
              <h3 id="detail-source">What the source says</h3>
              {quotes.map((e, i) => (
                <blockquote key={i} className="quote">
                  <p>{e.quote}</p>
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
                Read the announcement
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
