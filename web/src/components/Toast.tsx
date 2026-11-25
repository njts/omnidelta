import { useEffect, useState } from "react";

export interface ToastMessage {
  id: number;
  text: string;
  tone: "info" | "error";
}

/**
 * One short message at the bottom of the screen, read out by screen readers.
 * It replaces itself with the next message and leaves after a few seconds.
 */
export function Toast({ message }: { message: ToastMessage | null }) {
  const [visible, setVisible] = useState<ToastMessage | null>(null);

  useEffect(() => {
    if (!message) return;
    setVisible(message);
    const t = window.setTimeout(() => setVisible(null), message.tone === "error" ? 8000 : 4000);
    return () => window.clearTimeout(t);
  }, [message]);

  return (
    <div className="toast-region" role="status" aria-live="polite">
      {visible && (
        <p key={visible.id} className={visible.tone === "error" ? "toast toast-error" : "toast"}>
          {visible.text}
        </p>
      )}
    </div>
  );
}
