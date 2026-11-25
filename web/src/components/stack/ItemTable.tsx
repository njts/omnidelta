import { useState } from "react";
import type { StackItem, Workspace } from "../../api/model.gen";
import { location } from "../../lib/format";
import { blobURL, itemNote, versionText, type ItemGroup } from "../../lib/stack";
import { Highlight } from "../board/Highlight";
import { Path } from "../Path";

function Evidence({ it, ws }: { it: StackItem; ws: Workspace }) {
  const [all, setAll] = useState(false);
  if (it.evidence.length === 0) return <span className="muted">{it.added ? "Added by hand" : "–"}</span>;
  const shown = all ? it.evidence : it.evidence.slice(0, 1);
  const more = it.evidence.length - 1;
  return (
    <>
      {shown.map((e) => (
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
      {more > 0 && (
        <button type="button" className="link-button" aria-expanded={all} onClick={() => setAll((v) => !v)}>
          {all ? "Show one" : `and ${more} more`}
        </button>
      )}
    </>
  );
}

function ItemRow({ it, ws, onToggle }: { it: StackItem; ws: Workspace; onToggle: (it: StackItem) => void }) {
  const removed = it.state === "removed";
  const note = itemNote(it);
  const version = versionText(it);
  return (
    <tr className={removed ? "item is-removed" : "item"}>
      <th scope="row" className="item-name">
        <span className="item-label">{it.label}</span>
        {note && <span className="item-note">{note}</span>}
      </th>
      <td className={version ? "item-version" : "item-version no-version"}>
        {version ? <span>{version}</span> : <span className="muted">–</span>}
        {it.version && it.constraint && <span className="item-note">{it.constraint}</span>}
      </td>
      <td className="item-evidence">
        <Evidence it={it} ws={ws} />
      </td>
      <td className="item-action">
        <button
          type="button"
          className="link-button"
          onClick={() => onToggle(it)}
          aria-label={`${removed ? "Restore" : "Remove"} ${it.label}${it.version ? ` ${it.version}` : ""}`}
        >
          {removed ? "Restore" : "Remove"}
        </button>
      </td>
    </tr>
  );
}

/** One kind of item, as a table whose columns line up with every other group's. */
export function ItemTable({ group, ws, onToggle }: { group: ItemGroup; ws: Workspace; onToggle: (it: StackItem) => void }) {
  const [showIndirect, setShowIndirect] = useState(false);
  const { kind, direct, indirect } = group;
  const headingId = `group-${kind.key}`;
  return (
    <section className="stack-group" aria-labelledby={headingId}>
      <h2 id={headingId}>
        <span>{kind.label}</span>
        <span className="count">{direct.length}</span>
      </h2>
      {direct.length + indirect.length === 0 ? (
        <p className="stack-none">None found in this repo.</p>
      ) : (
        <table className="stack-table">
          <colgroup>
            <col className="c-name" />
            <col className="c-version" />
            <col />
            <col className="c-action" />
          </colgroup>
          <thead className="visually-hidden">
            <tr>
              <th scope="col">{kind.one ?? "Item"}</th>
              <th scope="col">Version</th>
              <th scope="col">Found in</th>
              <th scope="col">Watched</th>
            </tr>
          </thead>
          <tbody>
            {direct.map((it) => (
              <ItemRow key={it.id} it={it} ws={ws} onToggle={onToggle} />
            ))}
            {indirect.length > 0 && (
              <tr className="indirect-toggle">
                <td colSpan={4}>
                  <button type="button" className="link-button" aria-expanded={showIndirect} onClick={() => setShowIndirect((v) => !v)}>
                    {showIndirect ? "Hide" : "Show"} {indirect.length} {indirect.length === 1 ? "package" : "packages"} found only in
                    lockfiles
                  </button>
                </td>
              </tr>
            )}
            {showIndirect && indirect.map((it) => <ItemRow key={it.id} it={it} ws={ws} onToggle={onToggle} />)}
          </tbody>
        </table>
      )}
    </section>
  );
}
