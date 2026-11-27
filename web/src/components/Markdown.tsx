import { Check, Copy } from "lucide-react";
import { useState, type ReactNode } from "react";
import { Link } from "react-router";
import type { Align, Block, Inline, ListBlock } from "../lib/markdown";

export interface Resolve {
  link: (href: string) => { to: string; external: boolean };
  image: (src: string) => string | undefined; // undefined: the image is not shown
}

/** A command or a file's text, with a button that copies it. */
export function CodeBlock({ code, lang }: { code: string; lang?: string }) {
  const [copied, setCopied] = useState<"" | "done" | "failed">("");
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(code);
      setCopied("done");
    } catch {
      setCopied("failed");
    }
    window.setTimeout(() => setCopied(""), 2000);
  };
  return (
    <div className="md-code">
      <pre>
        <code data-lang={lang || undefined}>{code}</code>
      </pre>
      <button type="button" className="md-copy" onClick={() => void copy()}>
        {copied === "done" ? <Check className="icon" aria-hidden="true" /> : <Copy className="icon" aria-hidden="true" />}
        {copied === "done" ? "Copied" : copied === "failed" ? "Copy failed" : "Copy"}
      </button>
    </div>
  );
}

function Spans({ c, r }: { c: Inline[]; r: Resolve }): ReactNode {
  return c.map((x, i) => {
    switch (x.t) {
      case "text":
        return x.v;
      case "code":
        return (
          <code key={i} className="inline-code">
            {x.v}
          </code>
        );
      case "strong":
        return (
          <strong key={i}>
            <Spans c={x.c} r={r} />
          </strong>
        );
      case "em":
        return (
          <em key={i}>
            <Spans c={x.c} r={r} />
          </em>
        );
      case "image": {
        const src = r.image(x.src);
        return src ? <img key={i} src={src} alt={x.alt} /> : x.alt;
      }
      case "link": {
        const l = r.link(x.href);
        const body = <Spans c={x.c} r={r} />;
        if (l.external) {
          return (
            <a key={i} href={l.to} target="_blank" rel="noreferrer">
              {body}
            </a>
          );
        }
        return l.to.startsWith("#") ? (
          <a key={i} href={l.to}>
            {body}
          </a>
        ) : (
          <Link key={i} to={l.to}>
            {body}
          </Link>
        );
      }
    }
  });
}

const alignStyle = (a: Align) => (a ? { textAlign: a } : undefined);

function List({ b, r }: { b: ListBlock; r: Resolve }) {
  const items = b.items.map((it, i) => (
    <li key={i}>
      <Spans c={it.c} r={r} />
      {it.sub && <List b={it.sub} r={r} />}
    </li>
  ));
  return b.ordered ? <ol start={b.start === 1 ? undefined : b.start}>{items}</ol> : <ul>{items}</ul>;
}

/** Markdown blocks as the docs page shows them. */
export function Markdown({ blocks, resolve }: { blocks: Block[]; resolve: Resolve }) {
  return (
    <>
      {blocks.map((b, i) => {
        switch (b.t) {
          case "heading": {
            const H = (["h1", "h2", "h3", "h4"] as const)[Math.min(b.level, 4) - 1] ?? "h4";
            return (
              <H key={i} id={b.id}>
                <Spans c={b.c} r={resolve} />
              </H>
            );
          }
          case "para":
            return (
              <p key={i}>
                <Spans c={b.c} r={resolve} />
              </p>
            );
          case "list":
            return <List key={i} b={b} r={resolve} />;
          case "table":
            return (
              <div key={i} className="scroll">
                <table className="md-table">
                  <thead>
                    <tr>
                      {b.head.map((c, j) => (
                        <th key={j} scope="col" style={alignStyle(b.align[j])}>
                          <Spans c={c} r={resolve} />
                        </th>
                      ))}
                    </tr>
                  </thead>
                  <tbody>
                    {b.rows.map((row, k) => (
                      <tr key={k}>
                        {row.map((c, j) => (
                          <td key={j} style={alignStyle(b.align[j])}>
                            <Spans c={c} r={resolve} />
                          </td>
                        ))}
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            );
          case "code":
            return <CodeBlock key={i} code={b.v} lang={b.lang} />;
          case "quote":
            return (
              <blockquote key={i} className="md-quote">
                <Markdown blocks={b.c} resolve={resolve} />
              </blockquote>
            );
          case "image": {
            const src = resolve.image(b.src);
            return src ? (
              <figure key={i} className="md-figure">
                <img src={src} alt={b.alt} />
                {b.alt && <figcaption>{b.alt}</figcaption>}
              </figure>
            ) : null;
          }
          case "rule":
            return <hr key={i} />;
        }
      })}
    </>
  );
}
