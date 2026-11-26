import { useEffect, useRef, useState, type ReactNode } from "react";
import type { AgentSettings, Kind } from "../../api/model.gen";
import { useAgent, useAgentSettings, useCheckNow, useSetAgentSettings } from "../../api/queries";
import { until, useNow } from "../../lib/clock";
import { ErrorState, Skeleton } from "../States";
import { Switch } from "../Switch";
import { Toast, type ToastMessage } from "../Toast";

// The Claude models the agent may use, in the server's list.
const models = [
  { id: "claude-haiku-5-5", name: "Haiku 5.5", note: "The fastest. Reads long release notes at the least cost." },
  { id: "claude-sonnet-5-5", name: "Sonnet 5.5", note: "Faster than Opus, more careful than Haiku." },
  { id: "claude-opus-5-5", name: "Opus 5.5", note: "The most careful with code." },
  { id: "claude-fable-5-2", name: "Fable 5.2", note: "The newest Claude model." },
];

const kinds: { key: Kind; label: string }[] = [
  { key: "security", label: "Security fixes" },
  { key: "end_of_life", label: "End of life" },
  { key: "deprecation", label: "Deprecations" },
  { key: "api_change", label: "API changes" },
  { key: "feature", label: "New features" },
  { key: "pricing", label: "Pricing changes" },
];

const clock = (iso?: string) => (iso ? new Date(iso).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", hour12: false }) : "");

/** One setting: its name and what it does at the left, its control at the right. */
function Row({ title, note, wide = false, children }: { title: string; note?: ReactNode; wide?: boolean; children: ReactNode }) {
  return (
    <div className={wide ? "opt opt-wide" : "opt"}>
      <div className="opt-text">
        <p className="opt-title">{title}</p>
        {note && <p className="opt-note">{note}</p>}
      </div>
      <div className="opt-control">{children}</div>
    </div>
  );
}

/** A choice of a few values as pressed buttons. */
function Choice<T extends string | number>({
  label,
  value,
  options,
  onChange,
}: {
  label: string;
  value: T;
  options: { value: T; label: string }[];
  onChange: (v: T) => void;
}) {
  return (
    <div className="segmented" role="group" aria-label={label}>
      {options.map((o) => (
        <button key={String(o.value)} type="button" aria-pressed={o.value === value} onClick={() => o.value !== value && onChange(o.value)}>
          {o.label}
        </button>
      ))}
    </div>
  );
}

/** A Claude model, as tiles: its name and what it is like. */
function ModelTiles({ label, value, onChange }: { label: string; value: string; onChange: (id: string) => void }) {
  return (
    <div className="tiles" role="radiogroup" aria-label={label}>
      {models.map((m) => (
        <button
          key={m.id}
          type="button"
          role="radio"
          aria-checked={m.id === value}
          className="tile"
          onClick={() => m.id !== value && onChange(m.id)}
        >
          <span className="tile-name">{m.name}</span>
          <span className="tile-note">{m.note}</span>
          <span className="tile-id">{m.id}</span>
        </button>
      ))}
    </div>
  );
}

/** A number on a slider. It moves as you drag and is saved when you let go. */
function Slider({
  label,
  value,
  min,
  max,
  step = 1,
  unit,
  onCommit,
}: {
  label: string;
  value: number;
  min: number;
  max: number;
  step?: number;
  unit: string;
  onCommit: (v: number) => void;
}) {
  const [v, setV] = useState(value);
  const latest = useRef(value);
  useEffect(() => {
    setV(value);
    latest.current = value;
  }, [value]);
  const commit = () => {
    if (latest.current !== value) onCommit(latest.current);
  };
  return (
    <label className="slider">
      <span className="visually-hidden">{label}</span>
      <input
        type="range"
        min={min}
        max={max}
        step={step}
        value={v}
        onChange={(e) => {
          latest.current = Number(e.target.value);
          setV(latest.current);
        }}
        onPointerUp={commit}
        onKeyUp={commit}
        onBlur={commit}
      />
      <output className="slider-value">
        {v}
        {unit}
      </output>
    </label>
  );
}

/**
 * The agent's settings: whether it runs and how often it checks, the
 * models it reads, fixes and judges with, how sure it must be to act, and
 * what Auto-update may do on its own. Each change is kept at once and used
 * from the agent's next step.
 */
export function AgentSettingsSections() {
  const settings = useAgentSettings();
  const save = useSetAgentSettings();
  const agent = useAgent();
  const check = useCheckNow();
  const now = useNow(30_000);
  const [toast, setToast] = useState<ToastMessage | null>(null);
  const toastId = useRef(0);
  const s = settings.data;
  const say = (text: string, tone: ToastMessage["tone"] = "info") => setToast({ id: ++toastId.current, text, tone });
  const change = (next: Partial<AgentSettings>, words: string) => {
    if (!s) return;
    save.mutate({ ...s, ...next }, { onSuccess: () => say(words), onError: (e) => say(`Not saved: ${e.message}`, "error") });
  };
  const toggleKind = (k: Kind) => {
    if (!s) return;
    const on = s.autoKinds.includes(k);
    const next = on ? s.autoKinds.filter((x) => x !== k) : [...s.autoKinds, k];
    const label = kinds.find((x) => x.key === k)?.label ?? k;
    change({ autoKinds: next }, on ? `${label}: left for you` : `${label}: applied on its own`);
  };
  const a = agent.data;

  if (settings.isPending) return <Skeleton lines={8} label="Loading the agent's settings" />;
  if (settings.isError || !s)
    return <ErrorState title="The agent's settings did not load" error={settings.error} onRetry={() => void settings.refetch()} />;

  return (
    <>
      <section id="agent" className="settings-section" aria-labelledby="settings-agent">
        <div className="settings-aside">
          <h2 id="settings-agent">Agent</h2>
          <p>Whether it works on its own, and how often it reads every source.</p>
        </div>
        <div className="settings-main">
          <div className={s.paused ? "power is-paused" : "power"}>
            <div className="power-text">
              <p className="power-state">{s.paused ? "Paused" : "Running"}</p>
              <p className="opt-note">
                {s.paused
                  ? "It reads nothing and applies nothing on its own. Updates you start still run."
                  : "It reads your apps' sources, judges each change, and applies updates on its own where you allow it."}
              </p>
            </div>
            <Switch
              label="Agent running"
              checked={!s.paused}
              onChange={(on) => change({ paused: !on }, on ? "The agent is running" : "The agent is paused")}
            />
          </div>
          <Row wide title="Read every source" note="Each check reads the changelogs, releases and advisories of every watched app.">
            <Choice
              label="Read every source"
              value={s.checkHours}
              options={[1, 3, 6, 12, 24].map((h) => ({ value: h, label: h === 1 ? "Hourly" : `${h} h` }))}
              onChange={(h) => change({ checkHours: h }, h === 1 ? "Checks every hour" : `Checks every ${h} hours`)}
            />
          </Row>
          <Row
            title="Check now"
            note={
              a
                ? `Last check ${clock(a.lastCheck) || "not yet"}${a.nextCheck && !s.paused ? `, next ${until(a.nextCheck, now)}` : ""}.`
                : undefined
            }
          >
            <button
              type="button"
              className="btn-quiet"
              disabled={check.isPending}
              onClick={() =>
                check.mutate(undefined, {
                  onSuccess: () => say("Reading every source now"),
                  onError: (e) => say(`Could not start a check: ${e.message}`, "error"),
                })
              }
            >
              {check.isPending ? "Starting…" : "Read every source now"}
            </button>
          </Row>
        </div>
      </section>

      <section id="models" className="settings-section" aria-labelledby="settings-models">
        <div className="settings-aside">
          <h2 id="settings-models">Models</h2>
          <p>Claude reads release notes and drafts fixes; Jev judges what each change means for your code.</p>
        </div>
        <div className="settings-main">
          <div className="opt opt-wide">
            <div className="opt-text">
              <p className="opt-title">Reads release notes with</p>
              <p className="opt-note">It quotes each change it lists; a quote not in the source is dropped.</p>
            </div>
            <ModelTiles
              label="Reads release notes with"
              value={s.readerModel}
              onChange={(id) => change({ readerModel: id }, `Reads with ${id}`)}
            />
          </div>
          <div className="opt opt-wide">
            <div className="opt-text">
              <p className="opt-title">Drafts fixes with</p>
              <p className="opt-note">On a worker Sprite that can reach Anthropic only, with no shell.</p>
            </div>
            <ModelTiles
              label="Drafts fixes with"
              value={s.fixModel}
              onChange={(id) => change({ fixModel: id }, `Drafts fixes with ${id}`)}
            />
          </div>
          <Row title="Most turns for one fix" note="More turns let Claude read further into the code before it stops.">
            <Slider
              label="Most turns for one fix"
              value={s.fixTurns}
              min={10}
              max={80}
              step={5}
              unit=" turns"
              onCommit={(v) => change({ fixTurns: v }, `Fixes take up to ${v} turns`)}
            />
          </Row>
          <Row title="Judges with" note="Jev answers each question with a probability, never with text.">
            <Choice
              label="Judges with"
              value={s.jevModel}
              options={[
                { value: "jev-latest", label: "Jev" },
                { value: "jev-preview", label: "Jev preview" },
              ]}
              onChange={(m) => change({ jevModel: m }, m === "jev-latest" ? "Judges with Jev" : "Judges with Jev preview")}
            />
          </Row>
        </div>
      </section>

      <section id="judgment" className="settings-section" aria-labelledby="settings-judgment">
        <div className="settings-aside">
          <h2 id="settings-judgment">Judgment</h2>
          <p>How sure the agent must be to act without you. It applies to what is judged from now on.</p>
        </div>
        <div className="settings-main">
          <Row title="Act when Jev is at least" note="A verdict less sure than this waits for you in Needs you.">
            <Slider
              label="Act when Jev is at least"
              value={s.surePercent}
              min={50}
              max={95}
              unit="%"
              onCommit={(v) => change({ surePercent: v }, `Acts when ${v}% sure`)}
            />
          </Row>
          <Row title="Watch a source when it is at least" note="How likely a page must be official before the agent reads it.">
            <Slider
              label="Watch a source when it is at least"
              value={s.sourcePercent}
              min={50}
              max={95}
              unit="%"
              onCommit={(v) => change({ sourcePercent: v }, `Watches sources at ${v}% or more`)}
            />
          </Row>
        </div>
      </section>

      <section id="code-search" className="settings-section" aria-labelledby="settings-code">
        <div className="settings-aside">
          <h2 id="settings-code">Finding the code</h2>
          <p>
            A change is found in your code by the names and versions it gives. When no line names it, the agent searches your code by
            meaning in Pinecone, and Jev judges what that search finds.
          </p>
        </div>
        <div className="settings-main">
          <div className={a?.meaning.on ? "index-state is-on" : "index-state"}>
            <p className="index-title">Pinecone index</p>
            <p className="opt-note">
              {!a
                ? "Reading the index…"
                : !a.meaning.connected
                  ? "Pinecone is not connected, so changes are found by the names and versions they give. Add the Pinecone connector under Sprites, Connectors in the Fly dashboard."
                  : a.meaning.pieces === 0
                    ? "Connected. Each app's code goes into the index at the next check."
                    : `${a.meaning.pieces.toLocaleString()} pieces of code from ${a.meaning.apps} ${a.meaning.apps === 1 ? "app" : "apps"}, kept at the commit each app was last read at.`}
            </p>
          </div>
          <Row
            title="Search by meaning"
            note="For API changes, deprecations and end-of-life notices that no line of your code names."
          >
            <Switch
              label="Search by meaning"
              checked={s.meaningSearch}
              disabledReason={a && !a.meaning.connected ? "Needs the Pinecone connector" : undefined}
              onChange={(on) => change({ meaningSearch: on }, on ? "Searches your code by meaning" : "Finds changes by name only")}
            />
          </Row>
          <Row
            title="Count code found by meaning from"
            note="How sure Jev must be that the code uses what changed. A search by meaning always finds something: below this, the change is set aside and Jev's answer kept."
          >
            <Slider
              label="Count code found by meaning from"
              value={s.meaningPercent}
              min={50}
              max={95}
              unit="%"
              onCommit={(v) => change({ meaningPercent: v }, `Counts code found by meaning at ${v}%`)}
            />
          </Row>
          <p className="opt-note index-note">
            Pinecone keeps each watched app's own code in pieces of about 24 lines, one namespace per app, embedded with
            llama-text-embed-v2. Tests, generated and minified files are left out and credentials are blanked. A new commit sends only
            the pieces that changed.
          </p>
        </div>
      </section>

      <section id="auto-update" className="settings-section" aria-labelledby="settings-auto">
        <div className="settings-aside">
          <h2 id="settings-auto">Auto-update</h2>
          <p>What an app with Auto-update on gets from the agent on its own. It merges only what passed its tests.</p>
        </div>
        <div className="settings-main">
          <div className="opt opt-wide">
            <div className="opt-text">
              <p className="opt-title">Applies on its own</p>
              <p className="opt-note">The rest wait for you on the board.</p>
            </div>
            <div className="chips" role="group" aria-label="Applies on its own">
              {kinds.map((k) => (
                <button
                  key={k.key}
                  type="button"
                  className="chip"
                  aria-pressed={s.autoKinds.includes(k.key)}
                  onClick={() => toggleKind(k.key)}
                >
                  {k.label}
                </button>
              ))}
            </div>
          </div>
          <Row title="After a failed update, an app waits" note="Whatever broke one update is likely to break the next.">
            <Choice
              label="After a failed update, an app waits"
              value={s.failurePauseHours}
              options={[0, 1, 6, 24].map((h) => ({ value: h, label: h === 0 ? "No wait" : `${h} h` }))}
              onChange={(h) => change({ failurePauseHours: h }, h === 0 ? "No wait after a failure" : `Waits ${h} h after a failure`)}
            />
          </Row>
          <Row wide title="A test job may run for" note="A job still running then is stopped and reported as timed out.">
            <Choice
              label="A test job may run for"
              value={s.testMinutes}
              options={[5, 10, 15, 30, 60].map((m) => ({ value: m, label: `${m} min` }))}
              onChange={(m) => change({ testMinutes: m }, `Test jobs run up to ${m} minutes`)}
            />
          </Row>
          <Row title="Deploy to Fly.io after a merge" note="For apps linked to a Fly.io app, once a Fly.io token is added below.">
            <Switch
              label="Deploy to Fly.io after a merge"
              checked={s.deployAfterMerge}
              onChange={(on) => change({ deployAfterMerge: on }, on ? "Deploys after a merge" : "Merges without deploying")}
            />
          </Row>
        </div>
      </section>
      <Toast message={toast} />
    </>
  );
}
