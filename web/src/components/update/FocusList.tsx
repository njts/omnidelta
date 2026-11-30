import { ExternalLink } from "lucide-react";
import { useMemo, useState } from "react";
import { Link } from "react-router";
import type { AppUpdates, Update } from "../../api/api.gen";
import type { CardAction } from "../../api/queries";
import type { BoardItem } from "../../lib/board";
import { percent } from "../../lib/format";
import { usePublicView } from "../../lib/public";
import { tierChip, tiers, triage, type Tier } from "../../lib/triage";
import { changeText, groupUpdates, shortTitle } from "../../lib/updates";
import { Chip } from "../Chip";
import { Fold } from "../Fold";
import { KindIcon } from "../KindIcon";
import { Monogram } from "../Monogram";
import { InlineCode } from "./Evidence";

// How many rows a section shows before the rest wait behind a button.
const folded = 5;

// The change an upgrade's status comes from: the one an action applies to.
const stateUpdate = (b: BoardItem): Update => [b.item.lead, ...b.item.more].find((x) => x.card.id === b.card.id) ?? b.item.lead;

/** The one thing a waiting update offers, by its tier. */
export function TierAction({
  b,
  tier,
  busy,
  onAct,
}: {
  b: BoardItem;
  tier: Tier;
  busy: boolean;
  onAct: (u: Update, action: CardAction) => void;
}) {
  const w = b.card.work;
  // The read-only copy keeps only what reads: the pull request to look at.
  const readOnly = usePublicView();
  if (readOnly && tier !== "review") return null;
  switch (tier) {
    case "review":
      return w?.prUrl ? (
        <a className={w.testsPassed === true ? "btn btn-small" : "btn-quiet btn-small"} href={w.prUrl} target="_blank" rel="noreferrer">
          Review{w.prNumber ? ` #${w.prNumber}` : ""}
          <ExternalLink className="icon icon-after" aria-hidden="true" strokeWidth={1.75} />
        </a>
      ) : null;
    case "update":
      return (
        <button type="button" className="btn btn-small" onClick={() => onAct(b.item.lead, "update")} disabled={busy}>
          Update
        </button>
      );
    case "failed":
      return (
        <button type="button" className="btn-quiet btn-small" onClick={() => onAct(stateUpdate(b), "retry")} disabled={busy}>
          Try again
        </button>
      );
    case "nothing":
      return (
        <button type="button" className="btn-quiet btn-small" onClick={() => onAct(b.item.lead, "skip")} disabled={busy}>
          Skip
        </button>
      );
    default:
      return (
        <button type="button" className="btn-quiet btn-small" onClick={() => onAct(b.item.lead, "update")} disabled={busy}>
          Update
        </button>
      );
  }
}

/** One waiting update as a row: what, in a line; how it stands, on a chip; and the one thing to press. */
function Row({
  b,
  tier,
  showApp,
  open,
  busy,
  onOpen,
  onAct,
}: {
  b: BoardItem;
  tier: Tier | "running" | "queued";
  showApp: boolean;
  open: boolean;
  busy: boolean;
  onOpen: () => void;
  onAct: (u: Update, action: CardAction) => void;
}) {
  const u = b.item.lead;
  const change = changeText(u);
  const n = b.item.more.length + 1;
  const chip =
    tier === "running"
      ? { tone: "working" as const, label: "Updating" }
      : tier === "queued"
        ? { tone: "quiet" as const, label: "In line" }
        : tierChip(b, tier, percent);
  return (
    <li className={open ? "f-row is-open" : "f-row"} aria-current={open || undefined}>
      <button type="button" className="f-open" onClick={onOpen} aria-label={`${u.name}${change ? ` ${change}` : ""}: ${chip.label}. Details`}>
        <span className="f-what">
          <KindIcon kind={u.card.kind} />
          <span className="f-name">{u.name}</span>
          {change && <span className="u-change">{change}</span>}
          {showApp && <span className="f-app">{b.app.workspace.repo}</span>}
        </span>
        <span className="f-title">
          {tier === "running" && b.card.work?.step ? (
            b.card.work.step
          ) : (
            <>
              {n > 1 && <span className="u-more">{n} changes. </span>}
              <InlineCode text={shortTitle(b.card.title, u.name)} />
            </>
          )}
        </span>
      </button>
      <span className="f-chip">
        <Chip tone={chip.tone}>{chip.label}</Chip>
      </span>
      <span className="f-action">
        {tier !== "running" && tier !== "queued" && <TierAction b={b} tier={tier} busy={busy} onAct={onAct} />}
      </span>
    </li>
  );
}

/** A button that asks once more before it acts on many updates at once. */
function Confirmed({ label, question, busy, onYes }: { label: string; question: string; busy: boolean; onYes: () => void }) {
  const [asking, setAsking] = useState(false);
  if (!asking) {
    return (
      <button type="button" className="btn-quiet btn-small" onClick={() => setAsking(true)} disabled={busy}>
        {label}
      </button>
    );
  }
  return (
    <span className="f-confirm" role="group" aria-label={question}>
      <span>{question}</span>
      <button
        type="button"
        className="btn btn-small"
        disabled={busy}
        onClick={() => {
          setAsking(false);
          onYes();
        }}
      >
        Yes
      </button>
      <button type="button" className="btn-link" onClick={() => setAsking(false)}>
        Cancel
      </button>
    </span>
  );
}

/** A section's rows: the first few, and the rest behind a button. */
function Rows({
  items,
  tier,
  showApp,
  openId,
  busyCard,
  onOpen,
  onAct,
}: {
  items: BoardItem[];
  tier: Tier | "running" | "queued";
  showApp: boolean;
  openId: number;
  busyCard: number | undefined;
  onOpen: (b: BoardItem) => void;
  onAct: (u: Update, action: CardAction) => void;
}) {
  const [all, setAll] = useState(false);
  const shown = all ? items : items.slice(0, folded);
  return (
    <>
      <ul className="f-list">
        {shown.map((b) => {
          const cards = [b.item.lead, ...b.item.more];
          return (
            <Row
              key={b.item.key}
              b={b}
              tier={tier}
              showApp={showApp}
              open={cards.some((x) => x.card.id === openId)}
              busy={cards.some((x) => x.card.id === busyCard)}
              onOpen={() => onOpen(b)}
              onAct={onAct}
            />
          );
        })}
      </ul>
      {items.length > folded && (
        <button type="button" className="btn-link f-more" onClick={() => setAll(!all)} aria-expanded={all}>
          {all ? "Show fewer" : `Show all ${items.length}`}
        </button>
      )}
    </>
  );
}

/**
 * The updates as a to-do list: what waits for you, sorted by what it asks,
 * the few to act on now open and the rest folded. Each row is one line of
 * what, a chip, and one button; several can be started or skipped at once.
 */
export function FocusList({
  groups,
  openId,
  busyCard,
  bulkBusy,
  onOpen,
  onAct,
  onActMany,
}: {
  groups: AppUpdates[];
  openId: number;
  busyCard: number | undefined;
  bulkBusy: boolean;
  onOpen: (b: BoardItem) => void;
  onAct: (u: Update, action: CardAction) => void;
  onActMany: (list: Update[], action: "update" | "skip") => void;
}) {
  const t = useMemo(() => triage(groups), [groups]);
  const readOnly = usePublicView();
  const mine = groups.filter((g) => !g.workspace.reportOnly);
  const theirs = groups.filter((g) => g.workspace.reportOnly);
  const showApp = mine.length > 1;
  const row = { showApp, openId, busyCard, onOpen, onAct };
  // With nothing to act on now, the first section that has anything opens.
  const firstFilled = tiers.find((x) => t.tiers[x.key].length > 0)?.key;

  return (
    <div className="focus">
      {t.running.length > 0 && (
        <Fold title="Updating now" count={t.running.length} open>
          <Rows items={t.running} tier="running" {...row} />
        </Fold>
      )}
      {tiers.map((tier) => {
        const items = t.tiers[tier.key];
        if (items.length === 0) return null;
        const n = items.length;
        let action = null;
        if (readOnly) {
          // Nothing to start or skip in the read-only copy.
        } else if (tier.key === "update" && n > 1) {
          action = (
            <Confirmed
              label={`Update all ${n}`}
              question={`Start ${n} updates?`}
              busy={bulkBusy}
              onYes={() => onActMany(items.map((b) => b.item.lead), "update")}
            />
          );
        } else if (tier.key === "nothing") {
          action = (
            <Confirmed
              label={n > 1 ? `Skip all ${n}` : "Skip it"}
              question={n > 1 ? `Skip ${n} updates?` : "Skip this update?"}
              busy={bulkBusy}
              onYes={() => onActMany(items.map((b) => b.item.lead), "skip")}
            />
          );
        }
        return (
          <Fold
            key={tier.key}
            title={tier.title}
            count={n}
            hint={tier.hint}
            now={tier.now}
            open={tier.now || (t.now === 0 && tier.key === firstFilled)}
            action={action}
          >
            <Rows items={items} tier={tier.key} {...row} />
          </Fold>
        );
      })}
      {t.queued.length > 0 && (
        <Fold title="Omnidelta will do these" count={t.queued.length} hint="Auto-update is on: each is drafted, tested and merged when its tests pass.">
          <Rows items={t.queued} tier="queued" {...row} />
        </Fold>
      )}
      {theirs.length > 0 && (
        <Fold title="Other people's repos" count={theirs.length} hint="Read only: Omnidelta never writes to them. Each has a report.">
          <ul className="f-list">
            {theirs.map((g) => {
              const n = groupUpdates(g.updates).length;
              return (
                <li key={g.workspace.id} className="f-row">
                  <span className="f-open">
                    <span className="f-what">
                      <Monogram name={g.workspace.repo} theirs />
                      <span className="f-name">
                        {g.workspace.owner}/{g.workspace.repo}
                      </span>
                    </span>
                    <span className="f-title">{n === 1 ? "1 update found" : `${n} updates found`}</span>
                  </span>
                  <span className="f-chip" />
                  <span className="f-action">
                    <Link className="btn-quiet btn-small" to={`/apps/${g.workspace.owner}/${g.workspace.repo}/report`}>
                      Report
                    </Link>
                  </span>
                </li>
              );
            })}
          </ul>
        </Fold>
      )}
    </div>
  );
}
