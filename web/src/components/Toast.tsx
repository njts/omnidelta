import { useEffect, useState } from "react";

export interface ToastMessage {
  id: number;
  text: string;
  tone: "info" | "error";
  action?: { label: string; run: () => void }; // such as Undo
}

/**
 * One short message at the bottom right, read out by screen readers, only
 * about something the user just did. It replaces itself with the next one
 * and leaves after a few seconds; one with Undo stays a little longer.
 */
export function Toast({ message }: { message: ToastMessage | null }) {
  const [visible, setVisible] = useState<ToastMessage | null>(null);

  useEffect(() => {
    if (!message) return;
    setVisible(message);
    const t = window.setTimeout(() => setVisible(null), message.tone === "error" || message.action ? 8000 : 4000);
    return () => window.clearTimeout(t);
  }, [message]);

  return (
    <div className="toast-region" role="status" aria-live="polite">
      {visible && (
        <p key={visible.id} className={visible.tone === "error" ? "toast toast-error" : "toast"}>
          <span>{visible.text}</span>
          {visible.action && (
            <button
              type="button"
              className="toast-action"
              onClick={() => {
                visible.action?.run();
                setVisible(null);
              }}
            >
              {visible.action.label}
            </button>
          )}
        </p>
      )}
    </div>
  );
}
