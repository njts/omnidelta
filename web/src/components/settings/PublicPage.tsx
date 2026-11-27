import { useState, type FormEvent } from "react";
import { Link } from "react-router";
import { useApps, useLiveSettings, useSetLivePublic, useSetLiveSettings } from "../../api/queries";
import { CodeBlock } from "../Markdown";
import { ErrorState, Skeleton } from "../States";

const hhmm = (iso: string) => new Date(iso).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", hour12: false });

/**
 * The public page: which of your apps it shows, the Sprite that serves it,
 * how its last push went, and whether anyone may open it.
 */
export function PublicPageSettings() {
  const st = useLiveSettings();
  const apps = useApps();
  const save = useSetLiveSettings();
  const flip = useSetLivePublic();
  const [chosen, setChosen] = useState<string[] | null>(null);
  const [sprite, setSprite] = useState<string | null>(null);
  const [confirming, setConfirming] = useState(false);
  const set = st.data?.settings;
  const state = st.data?.state;
  const own = (apps.data?.apps ?? []).filter((a) => a.workspace?.watching && !a.workspace.reportOnly);
  const picked = chosen ?? set?.apps ?? [];
  const name = sprite ?? set?.sprite ?? "";
  const changed = chosen !== null || sprite !== null;
  const shown = (set?.apps.length ?? 0) > 0 && !!set?.sprite;

  const toggle = (full: string, on: boolean) => setChosen(on ? [...picked, full] : picked.filter((x) => x !== full));
  const onSave = (e: FormEvent) => {
    e.preventDefault();
    save.mutate(
      { apps: picked, sprite: name.trim() || "omnidelta-live" },
      {
        onSuccess: () => {
          setChosen(null);
          setSprite(null);
        },
      },
    );
  };

  return (
    <section id="public-page" className="settings-section" aria-labelledby="settings-live">
      <div className="settings-aside">
        <h2 id="settings-live">Public page</h2>
        <p>
          A read-only page of the agent at work on the apps you choose, for anyone with its link. A Sprite of its own serves it, with no
          credentials and no connector; the agent writes the page to it after its work.
        </p>
      </div>
      <div className="settings-main">
        {st.isPending && <Skeleton lines={3} label="Loading the public page" />}
        {st.isError && <ErrorState title="The public page's settings did not load" error={st.error} onRetry={() => void st.refetch()} />}
        {st.data && !st.data.ready && <p className="item-note">It needs the Sprites token, to write the page to its Sprite.</p>}
        {st.data && (
          <form className="live-form" onSubmit={onSave}>
            <fieldset className="live-apps">
              <legend>Apps it shows</legend>
              {apps.isPending && <Skeleton lines={2} label="Loading your apps" />}
              {apps.data && own.length === 0 && (
                <p className="item-note">Watch one of your own apps first. Someone else's repo is never shown in public.</p>
              )}
              {own.map((a) => {
                const full = `${a.repo.owner}/${a.repo.name}`;
                return (
                  <label key={full} className="live-app">
                    <input type="checkbox" checked={picked.includes(full)} onChange={(e) => toggle(full, e.target.checked)} />
                    <span>{full}</span>
                  </label>
                );
              })}
            </fieldset>
            <label className="live-sprite">
              <span>Its Sprite</span>
              <input value={name} placeholder="omnidelta-live" onChange={(e) => setSprite(e.target.value)} autoComplete="off" spellCheck={false} />
            </label>
            {/* A form's button sends it. */}
            <button className="btn" disabled={save.isPending || !changed}>
              {save.isPending ? "Saving" : "Save"}
            </button>
          </form>
        )}
        {save.isError && (
          <p className="settings-return error" role="alert">
            {save.error.message}
          </p>
        )}

        {shown && state && (
          <div className="live-status" role="status">
            {state.problem ? (
              <p className="settings-return error">The last push failed: {state.problem}</p>
            ) : state.pushedAt ? (
              <p className="settings-return">
                Written to {set?.sprite} at {hhmm(state.pushedAt)}.{" "}
                {state.public ? "Anyone with the link can open it." : "Only your Fly.io organization can open it."}
              </p>
            ) : (
              <p className="item-note">Writing the page to {set?.sprite}.</p>
            )}
            <ul className="settings-actions">
              <li>
                <Link to="/live">Preview it</Link>
              </li>
              {state.url && (
                <li>
                  <a href={state.url} target="_blank" rel="noreferrer">
                    Open {set?.sprite}
                  </a>
                </li>
              )}
            </ul>
            {state.public ? (
              <button type="button" className="btn-quiet btn-small" onClick={() => flip.mutate(false)} disabled={flip.isPending}>
                Make it private
              </button>
            ) : confirming ? (
              <div className="live-confirm">
                <p>
                  Anyone with the link will see these apps' updates: the lines of code they touch, the pull requests and the test
                  results. Nothing else.
                </p>
                <button
                  type="button"
                  className="btn"
                  onClick={() => flip.mutate(true, { onSettled: () => setConfirming(false) })}
                  disabled={flip.isPending}
                >
                  Make it public
                </button>{" "}
                <button type="button" className="btn-link" onClick={() => setConfirming(false)}>
                  Cancel
                </button>
              </div>
            ) : (
              <button type="button" className="btn-quiet btn-small" onClick={() => setConfirming(true)} disabled={!state.pushedAt}>
                Make it public
              </button>
            )}
            {flip.isError && (
              <p className="settings-return error" role="alert">
                {flip.error.message}
              </p>
            )}
          </div>
        )}

        <details className="live-create">
          <summary>Create its Sprite</summary>
          <p>Once, with the install: it makes the Sprite, puts Omnidelta on it, and starts the page. Its URL starts private.</p>
          <CodeBlock
            lang="sh"
            code={"export OMNIDELTA_LIVE=1\ncurl -fsSL https://raw.githubusercontent.com/njts/omnidelta/main/install.sh | bash"}
          />
        </details>
      </div>
    </section>
  );
}
