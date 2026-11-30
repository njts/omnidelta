import * as Dialog from "@radix-ui/react-dialog";
import { usePublicView } from "../lib/public";
import { useEffect, useId, useMemo, useRef, useState, type KeyboardEvent } from "react";
import { useNavigate } from "react-router";
import { useApps, useUpdates } from "../api/queries";
import { rank, searchDocs, type Hit } from "../lib/search";
import { changeText, shortTitle } from "../lib/updates";

const pages: Hit[] = [
  { title: "Agent", hint: "What it watches, its week, and what waits for you", to: "/" },
  { title: "Updates", hint: "Every open update, as a board or a list", to: "/updates" },
  { title: "Apps", hint: "Your repos, with Watch and Auto-update", to: "/apps" },
  { title: "Flow", hint: "Where changes come from, and where each update stands", to: "/flow" },
  { title: "Activity", hint: "Pull requests, merges, deploys and failures", to: "/activity" },
  { title: "Settings", hint: "The agent, its models, connections and Fly.io", to: "/settings" },
  { title: "Set up", hint: "What this install has, step by step", to: "/setup" },
  { title: "Docs", hint: "How Omnidelta works", to: "/docs" },
];

interface Group {
  label: string;
  hits: Hit[];
}

/** What the palette lists for a query: pages, apps, open updates and docs sections. */
function useResults(q: string): Group[] {
  const apps = useApps();
  const updates = useUpdates();
  return useMemo(() => {
    const own = apps.data?.apps ?? [];
    const others = apps.data?.others ?? [];
    const appHits: Hit[] = [...own.filter((a) => a.workspace?.watching), ...others, ...own.filter((a) => !a.workspace?.watching)].map(
      (a) => ({
        title: a.repo.name,
        hint: `${a.repo.owner}/${a.repo.name}${a.workspace?.watching ? `, watched, ${a.updates} open ${a.updates === 1 ? "update" : "updates"}` : ""}`,
        to: `/apps/${a.repo.owner}/${a.repo.name}`,
      }),
    );
    const updateHits: Hit[] = (updates.data?.apps ?? []).flatMap((g) =>
      g.updates.map((u) => ({
        title: `${u.name} ${changeText(u)}`.trim(),
        hint: `${g.workspace.repo}: ${shortTitle(u.card.title, u.name)}`,
        to: `/updates?update=${u.card.id}`,
      })),
    );
    const out: Group[] = [
      { label: "Pages", hits: rank(pages, q, (h) => h.title, (h) => h.hint, 8) },
      { label: "Apps", hits: rank(appHits, q, (h) => h.title, (h) => h.hint, q ? 6 : 4) },
    ];
    if (q.trim()) {
      out.push({ label: "Updates", hits: rank(updateHits, q, (h) => h.title, (h) => h.hint, 6) });
      out.push({ label: "Docs", hits: searchDocs(q, 6) });
    }
    return out.filter((g) => g.hits.length > 0);
  }, [apps.data, updates.data, q]);
}

function Palette({ onClose }: { onClose: () => void }) {
  const [q, setQ] = useState("");
  const [active, setActive] = useState(0);
  const navigate = useNavigate();
  const readOnly = usePublicView();
  const all = useResults(q);
  const groups = readOnly
    ? all.map((g) => ({ ...g, hits: g.hits.filter((h) => /^\/(updates|activity|week|docs)?(\/|\?|#|$)/.test(h.to)) })).filter((g) => g.hits.length > 0)
    : all;
  const flat = groups.flatMap((g) => g.hits);
  const list = useId();
  const listRef = useRef<HTMLDivElement>(null);
  const at = Math.min(active, Math.max(flat.length - 1, 0));

  useEffect(() => setActive(0), [q]);
  useEffect(() => {
    listRef.current?.querySelector(`[data-index="${at}"]`)?.scrollIntoView({ block: "nearest" });
  }, [at]);

  const go = (h: Hit | undefined) => {
    if (!h) return;
    onClose();
    navigate(h.to);
  };
  const onKey = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === "ArrowDown") {
      e.preventDefault();
      setActive((i) => (flat.length ? (i + 1) % flat.length : 0));
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      setActive((i) => (flat.length ? (i - 1 + flat.length) % flat.length : 0));
    } else if (e.key === "Enter") {
      e.preventDefault();
      go(flat[at]);
    }
  };

  let n = -1;
  return (
    <>
      <input
        className="palette-input"
        autoFocus
        value={q}
        onChange={(e) => setQ(e.target.value)}
        onKeyDown={onKey}
        placeholder="Go to a page, an app, an update or the docs"
        role="combobox"
        aria-expanded="true"
        aria-controls={list}
        aria-activedescendant={flat.length ? `${list}-${at}` : undefined}
        aria-label="Search"
        spellCheck={false}
      />
      <div className="palette-list" id={list} role="listbox" aria-label="Results" ref={listRef}>
        {flat.length === 0 && <p className="palette-empty">Nothing matches “{q.trim()}”.</p>}
        {groups.map((g) => (
          <div key={g.label} role="group" aria-label={g.label} className="palette-group">
            <p className="palette-group-label" aria-hidden="true">
              {g.label}
            </p>
            {g.hits.map((h) => {
              n += 1;
              const i = n;
              return (
                <div
                  key={`${g.label}:${h.to}`}
                  id={`${list}-${i}`}
                  data-index={i}
                  role="option"
                  aria-selected={i === at}
                  className="palette-item"
                  onMouseMove={() => i !== at && setActive(i)}
                  onClick={() => go(h)}
                >
                  <span className="palette-title">{h.title}</span>
                  <span className="palette-hint">{h.hint}</span>
                </div>
              );
            })}
          </div>
        ))}
      </div>
      <p className="palette-keys" aria-hidden="true">
        <kbd>↑</kbd> <kbd>↓</kbd> to move <kbd>Enter</kbd> to open <kbd>Esc</kbd> to close
      </p>
    </>
  );
}

/** Opens the palette from anywhere with Cmd-K or Ctrl-K, and from the masthead. */
export function useCommandPalette() {
  const [open, setOpen] = useState(false);
  useEffect(() => {
    const onKey = (e: globalThis.KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setOpen((o) => !o);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);
  return { open, setOpen };
}

/**
 * One place to go anywhere: the app's pages, the apps, their open updates
 * and every section of the docs, chosen by typing and the keyboard.
 */
export function CommandPalette({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  return (
    <Dialog.Root open={open} onOpenChange={onOpenChange}>
      <Dialog.Portal>
        <Dialog.Overlay className="overlay" />
        <Dialog.Content className="dialog palette" aria-describedby={undefined}>
          <Dialog.Title className="visually-hidden">Search</Dialog.Title>
          {open && <Palette onClose={() => onOpenChange(false)} />}
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
