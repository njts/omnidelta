import { useId } from "react";

/**
 * A square-cornered switch that takes effect at once. Its name never
 * changes ("Auto-update shop-api"); the On or Off word beside the track is
 * for sight, the state for assistive tech is aria-checked. An unavailable
 * switch stays focusable and says why.
 */
export function Switch({
  label,
  checked,
  onChange,
  disabledReason,
  saving,
}: {
  label: string;
  checked: boolean;
  onChange: (next: boolean) => void;
  disabledReason?: string;
  saving?: boolean;
}) {
  const reasonId = useId();
  const unavailable = Boolean(disabledReason);
  return (
    <span className="switch-field">
      <button
        type="button"
        role="switch"
        aria-checked={checked}
        aria-label={label}
        aria-disabled={unavailable || undefined}
        aria-describedby={unavailable ? reasonId : undefined}
        className="switch"
        data-on={checked}
        onClick={() => {
          if (!unavailable && !saving) onChange(!checked);
        }}
      >
        <span className="switch-track" aria-hidden="true">
          <span className="switch-knob" />
        </span>
        <span className="switch-word" aria-hidden="true">
          {saving ? "Saving" : checked ? "On" : "Off"}
        </span>
      </button>
      {unavailable && (
        <span id={reasonId} className="switch-reason">
          {disabledReason}
        </span>
      )}
      <span className="visually-hidden" role="status">
        {saving ? `Saving ${label}` : ""}
      </span>
    </span>
  );
}
