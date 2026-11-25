import { useMemo, useRef, useState } from "react";
import { Link, useSearchParams } from "react-router";
import type { AppUpdates, Update } from "../api/api.gen";
import { useCardAction, useMeta, useUpdates, type CardAction } from "../api/queries";
import { EmptyState, ErrorState } from "../components/States";
import { Status } from "../components/Status";
import { Toast, type ToastMessage } from "../components/Toast";
import { UpdateRow } from "../components/update/UpdateRow";
import { UpdateSheet } from "../components/update/UpdateSheet";
import { groupUpdates, type UpdateItem } from "../lib/updates";

// "{Noun} {past participle}": what the user's action did.
const doneWords: Record<CardAction, string> = {
  update: "update started",
  retry: "update started again",
  skip: "update skipped",
  restore: "update brought back",
};

/** Placeholder rows that take the room the list will take. */
export function RowsSkeleton({ rows = 4 }: { rows?: number }) {
  return (
    <ul className="u-list" aria-hidden="true">
      {Array.from({ length: rows }, (_, i) => (
        <li key={i} className="u-row u-row-skeleton">
          <span className="skeleton-line" />
          <span className="skeleton-line skeleton-short" />
        </li>
      ))}
    </ul>
  );
}

const folded = 5;

/** One app's updates, one row per upgrade, under its name; past five, the rest wait behind a button. */
export function UpdateGroup({
  g,
  titled,
  busyCard,
  openId,
  onOpen,
  onAct,
}: {
  g: AppUpdates;
  titled: boolean;
  busyCard: number | undefined;
  openId?: number;
  onOpen: (u: Update) => void;
  onAct: (u: Update, action: CardAction) => void;
}) {
  const ws = g.workspace;
  const items = useMemo(() => groupUpdates(g.updates), [g.updates]);
  const [all, setAll] = useState(false);
  const shown = all ? items : items.slice(0, folded);
  const n = items.length;
  const byId = new Map(g.updates.map((u) => [u.card.id, u]));
  return (
    <section className="u-group" aria-label={`${ws.repo}: ${n} updates`}>
      {titled && (
        <header className="u-group-head">
          <h2>
            <Link to={`/apps/${ws.owner}/${ws.repo}`}>{ws.repo}</Link>
          </h2>
          <span className="u-count">{n === 1 ? "1 update" : `${n} updates`}</span>
          {g.working && <Status tone="working">Updating now</Status>}
          {ws.reportOnly && <span className="u-auto">Report only</span>}
          {!ws.reportOnly && ws.autoUpdate && <span className="u-auto">Updates itself</span>}
        </header>
      )}
      <ul className="u-list">
        {shown.map((it) => (
          <UpdateRow
            key={it.key}
            item={it}
            ws={ws}
            busy={[it.lead, ...it.more].some((x) => x.card.id === busyCard)}
            open={[it.lead, ...it.more].some((x) => x.card.id === openId)}
            onOpen={() => onOpen(it.lead)}
            onAct={(cardId, a) => onAct(byId.get(cardId) ?? it.lead, a)}
          />
        ))}
      </ul>
      {n > folded && (
        <button type="button" className="btn-link u-fold" onClick={() => setAll(!all)} aria-expanded={all}>
          {all ? "Show fewer" : `Show all ${n}`}
        </button>
      )}
    </section>
  );
}

/** Opens an update's details from the address, and acts on updates with a word of what happened. */
export function useUpdateActions() {
  const [params, setParams] = useSearchParams();
  const act = useCardAction();
  const [toast, setToast] = useState<ToastMessage | null>(null);
  const toastId = useRef(0);
  const openId = Number(params.get("update")) || 0;
  const open = (u: Update) =>
    setParams((p) => {
      p.set("update", String(u.card.id));
      return p;
    });
  const close = () =>
    setParams((p) => {
      p.delete("update");
      return p;
    });
  const run = (u: Update, action: CardAction) =>
    act.mutate(
      { cardId: u.card.id, action },
      {
        onSuccess: () =>
          setToast({
            id: ++toastId.current,
            text: `${u.name} ${doneWords[action]}`,
            tone: "info",
            action: action === "skip" ? { label: "Undo", run: () => run(u, "restore") } : undefined,
          }),
        onError: (err) => setToast({ id: ++toastId.current, text: `Could not change ${u.name}: ${err.message}`, tone: "error" }),
      },
    );
  return { openId, open, close, run, busyCard: act.isPending ? act.variables?.cardId : undefined, toast };
}

/** The upgrade that holds a card, and its app, for the sheet the address opens. */
export function findItem(groups: AppUpdates[], cardId: number): { item: UpdateItem; g: AppUpdates; updates: Map<number, Update> } | undefined {
  if (!cardId) return undefined;
  for (const g of groups) {
    for (const item of groupUpdates(g.updates)) {
      if ([item.lead, ...item.more].some((x) => x.card.id === cardId)) {
        return { item, g, updates: new Map(g.updates.map((u) => [u.card.id, u])) };
      }
    }
  }
  return undefined;
}

export function UpdatesPage() {
  const updates = useUpdates();
  const meta = useMeta();
  const { openId, open, close, run, busyCard, toast } = useUpdateActions();
  const verdicts = new Map((meta.data?.verdicts ?? []).map((v) => [v.key, v.label]));
  const data = updates.data;
  const total = data?.apps.reduce((n, g) => n + g.updates.length, 0) ?? 0;
  const selected = findItem(data?.apps ?? [], openId);

  let lead = "Everything your watched apps need, the most urgent first.";
  if (data && total > 0) {
    const apps = data.apps.length;
    const upgrades = data.apps.reduce((n, g) => n + groupUpdates(g.updates).length, 0);
    lead = `${upgrades === 1 ? "1 update" : `${upgrades} updates`} in ${apps === 1 ? "1 app" : `${apps} apps`}.`;
    if (data.upToDate.length) lead += ` ${data.upToDate.length === 1 ? "1 app is" : `${data.upToDate.length} apps are`} up to date.`;
  }

  return (
    <div className="page page-narrow">
      <div className="page-head">
        <h1>Updates</h1>
        <p className="lead">{lead}</p>
      </div>
      {updates.isPending && <RowsSkeleton />}
      {updates.isError && <ErrorState title="The updates did not load" error={updates.error} onRetry={() => void updates.refetch()} />}
      {data && data.watching === 0 && (
        <EmptyState title="Choose the apps Omnidelta looks after">
          <p>Turn on Watch for an app and its updates show here.</p>
          <Link className="btn" to="/apps">
            Choose apps
          </Link>
        </EmptyState>
      )}
      {data && data.watching > 0 && total === 0 && (
        <EmptyState title={data.watching === 1 ? "Your watched app is up to date" : `All ${data.watching} watched apps are up to date`}>
          <p>Omnidelta checks every app's sources each hour.</p>
          <Link to="/activity">See what it did</Link>
        </EmptyState>
      )}
      {data?.apps.map((g) => (
        <UpdateGroup key={g.workspace.id} g={g} titled busyCard={busyCard} openId={openId} onOpen={open} onAct={run} />
      ))}
      {data && total > 0 && data.upToDate.length > 0 && (
        <p className="u-uptodate">Up to date: {data.upToDate.map((n) => n.split("/")[1]).join(", ")}.</p>
      )}
      {selected && (
        <UpdateSheet
          item={selected.item}
          ws={selected.g.workspace}
          deploy={selected.g.deploy}
          verdicts={verdicts}
          busy={[selected.item.lead, ...selected.item.more].some((x) => x.card.id === busyCard)}
          onClose={close}
          onAct={(cardId, a) => run(selected.updates.get(cardId) ?? selected.item.lead, a)}
        />
      )}
      <Toast message={toast} />
    </div>
  );
}
