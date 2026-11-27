import { useEffect, useMemo, useState } from "react";
import { Link, NavLink, useLocation, useParams } from "react-router";
import { Markdown, type Resolve } from "../components/Markdown";
import { docGroups, docImage, docLink, docPages, docPath, repoURL } from "../lib/docs";
import { parseMarkdown } from "../lib/markdown";
import { NotFoundPage } from "./NotFoundPage";

/** Copies a page's Markdown, to paste into a coding agent or a note. */
function CopyMarkdown({ md }: { md: string }) {
  const [state, setState] = useState<"" | "done" | "failed">("");
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(md);
      setState("done");
    } catch {
      setState("failed");
    }
    window.setTimeout(() => setState(""), 2000);
  };
  return (
    <button type="button" className="btn-quiet btn-small" onClick={() => void copy()}>
      {state === "done" ? "Copied" : state === "failed" ? "Copy failed" : "Copy as Markdown"}
    </button>
  );
}

/**
 * The docs: the repo's own Markdown, so GitHub and the app say the same.
 * An index of pages at the left, the page, and its sections at the right.
 */
export function DocsPage() {
  const { page = "" } = useParams();
  const { hash } = useLocation();
  const doc = docPages.find((d) => d.slug === page);
  const blocks = useMemo(() => (doc ? parseMarkdown(doc.md) : []), [doc]);

  // A new page starts at its top; an anchor scrolls to its section.
  useEffect(() => {
    if (!hash) {
      window.scrollTo(0, 0);
      return;
    }
    document.getElementById(decodeURIComponent(hash.slice(1)))?.scrollIntoView();
  }, [doc, hash]);

  if (!doc) return <NotFoundPage />;
  const sections = blocks.filter((b) => b.t === "heading" && b.level === 2);
  const at = docPages.indexOf(doc);
  const prev = docPages[at - 1];
  const next = docPages[at + 1];
  const resolve: Resolve = { link: (href) => docLink(href, doc), image: docImage };

  return (
    <div className="page docs-page">
      <nav className="docs-index" aria-label="Docs">
        {docGroups.map((g) => (
          <div key={g.label} className="docs-group">
            <p className="docs-group-label">{g.label}</p>
            {g.pages.map((p) => (
              <NavLink key={p.slug} to={docPath(p)} end>
                {p.title}
              </NavLink>
            ))}
            {g.label === "Running it" && <NavLink to="/setup">Setup checklist</NavLink>}
          </div>
        ))}
      </nav>

      <article className="docs-body">
        <div className="docs-tools">
          <CopyMarkdown md={doc.md} />
          <a className="btn-link" href={`${repoURL}/blob/main/${doc.file}`} target="_blank" rel="noreferrer">
            On GitHub
          </a>
        </div>
        <div className="md">
          <Markdown blocks={blocks} resolve={resolve} />
        </div>
        <nav className="docs-pager" aria-label="Next and previous pages">
          {prev ? (
            <Link to={docPath(prev)} className="docs-prev">
              <span className="docs-pager-label">Previous</span>
              {prev.title}
            </Link>
          ) : (
            <span />
          )}
          {next && (
            <Link to={docPath(next)} className="docs-next">
              <span className="docs-pager-label">Next</span>
              {next.title}
            </Link>
          )}
        </nav>
      </article>

      {sections.length > 1 && (
        <aside className="docs-toc" aria-labelledby="docs-toc-title">
          <p id="docs-toc-title" className="docs-group-label">
            On this page
          </p>
          <ol>
            {sections.map((s) =>
              s.t === "heading" ? (
                <li key={s.id}>
                  <a href={`#${s.id}`} aria-current={hash === `#${s.id}` ? "location" : undefined}>
                    {s.text}
                  </a>
                </li>
              ) : null,
            )}
          </ol>
        </aside>
      )}
    </div>
  );
}
