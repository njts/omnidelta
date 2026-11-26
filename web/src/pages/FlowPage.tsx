import { Link, useSearchParams } from "react-router";
import { useBoardUpdates, useMeta, useStack, useWorkspaces } from "../api/queries";
import { StackFlow } from "../components/flow/StackFlow";
import { Monogram } from "../components/Monogram";
import { EmptyState, ErrorState, Skeleton } from "../components/States";
import { Toast } from "../components/Toast";
import { findItem, useUpdateActions } from "../components/update/actions";
import { UpdateSheet } from "../components/update/UpdateSheet";

/**
 * The stack flow of a watched app, live: where its changes come from, what
 * it depends on, and where each of its updates stands. One app at a time,
 * the user's own first.
 */
export function FlowPage() {
  const [params, setParams] = useSearchParams();
  const workspaces = useWorkspaces();
  const watched = (workspaces.data ?? [])
    .map((w) => w.workspace)
    .filter((w) => w.watching)
    .sort((a, b) => Number(a.reportOnly) - Number(b.reportOnly) || a.repo.localeCompare(b.repo));
  const repo = params.get("app") ?? watched[0]?.repo ?? "";
  const ws = watched.find((w) => w.repo === repo);
  const stack = useStack(ws?.id ?? 0, Boolean(ws));
  const board = useBoardUpdates(Boolean(ws));
  const meta = useMeta();
  const actions = useUpdateActions();
  const group = board.data?.apps.find((g) => g.workspace.id === ws?.id);
  const selected = group ? findItem([group], actions.openId) : undefined;
  const verdicts = new Map((meta.data?.verdicts ?? []).map((v) => [v.key, v.label]));
  const choose = (r: string) =>
    setParams((p) => {
      p.set("app", r);
      p.delete("update");
      return p;
    });

  return (
    <div className="page page-narrow">
      <div className="page-head page-head-row">
        <div className="page-head">
          <h1>Flow</h1>
          <p className="lead">How changes reach an app, live: from their sources, through its stack, to its updates.</p>
        </div>
        {watched.length > 1 && (
          <div className="page-tools">
            <label className="select">
              <span className="visually-hidden">Show the flow of</span>
              <select value={repo} onChange={(e) => choose(e.target.value)}>
                {watched.map((w) => (
                  <option key={w.id} value={w.repo}>
                    {w.repo}
                  </option>
                ))}
              </select>
            </label>
          </div>
        )}
      </div>

      {workspaces.isPending && <Skeleton lines={4} label="Loading your apps" />}
      {workspaces.isError && (
        <ErrorState title="Your apps did not load" error={workspaces.error} onRetry={() => void workspaces.refetch()} />
      )}
      {workspaces.data && watched.length === 0 && (
        <EmptyState title="Watch an app to see its flow">
          <p>Omnidelta reads what an app depends on, finds where each one announces its changes, and follows them into updates.</p>
          <Link className="btn" to="/apps">
            Choose apps
          </Link>
        </EmptyState>
      )}

      {ws && (
        <div className="flow-head">
          <Monogram name={ws.repo} theirs={ws.reportOnly} />
          <Link to={`/apps/${ws.owner}/${ws.repo}`}>{ws.repo}</Link>
          {group?.working && <span className="flow-live">Updating now</span>}
        </div>
      )}
      {stack.isPending && ws && <Skeleton lines={8} label="Reading the stack" />}
      {stack.isError && <ErrorState title="The stack did not load" error={stack.error} onRetry={() => void stack.refetch()} />}
      {stack.data && <StackFlow stack={stack.data.items} group={group} onOpen={actions.open} />}

      {selected && (
        <UpdateSheet
          item={selected.item}
          ws={selected.g.workspace}
          deploy={selected.g.deploy}
          verdicts={verdicts}
          beside={false}
          busy={[selected.item.lead, ...selected.item.more].some((x) => x.card.id === actions.busyCard)}
          onClose={actions.close}
          onAct={(cardId, a) => actions.run(selected.updates.get(cardId) ?? selected.item.lead, a)}
        />
      )}
      <Toast message={actions.toast} />
    </div>
  );
}
