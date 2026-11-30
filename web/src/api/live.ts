import { useEffect, useState } from "react";
import { useQueryClient, type QueryClient } from "@tanstack/react-query";
import {
  EventTypeCardCreated,
  EventTypeCardMoved,
  EventTypeCardUpdated,
  EventTypeStackUpdated,
  EventTypeWorkspaceCreated,
  EventTypeWorkspaceUpdated,
  type Event,
} from "./api.gen";
import { keys } from "./queries";

export type LiveState = "connecting" | "live" | "paused" | "offline";

const eventTypes = [
  EventTypeWorkspaceCreated,
  EventTypeWorkspaceUpdated,
  EventTypeStackUpdated,
  EventTypeCardCreated,
  EventTypeCardUpdated,
  EventTypeCardMoved,
];

function parse(data: string): Event | undefined {
  try {
    const v: unknown = JSON.parse(data);
    if (typeof v === "object" && v !== null && "type" in v && "workspaceId" in v) return v as Event;
  } catch {
    // ignore a malformed message; the next one or a refetch brings the state
  }
  return undefined;
}

function apply(qc: QueryClient, e: Event): void {
  switch (e.type) {
    case EventTypeWorkspaceCreated:
      void qc.invalidateQueries({ queryKey: keys.workspaces });
      return;
    case EventTypeWorkspaceUpdated:
      void qc.invalidateQueries({ queryKey: keys.workspaces });
      void qc.invalidateQueries({ queryKey: keys.stack(e.workspaceId) });
      void qc.invalidateQueries({ queryKey: keys.workspaceBoard(e.workspaceId) });
      void qc.invalidateQueries({ queryKey: keys.apps });
      void qc.invalidateQueries({ queryKey: ["app"] });
      void qc.invalidateQueries({ queryKey: keys.updates });
      void qc.invalidateQueries({ queryKey: keys.activity });
      void qc.invalidateQueries({ queryKey: keys.agent });
      return;
    case EventTypeStackUpdated:
      void qc.invalidateQueries({ queryKey: keys.stack(e.workspaceId) });
      return;
    case EventTypeCardCreated:
    case EventTypeCardUpdated:
    case EventTypeCardMoved:
      void qc.invalidateQueries({ queryKey: keys.workspaceBoard(e.workspaceId) });
      void qc.invalidateQueries({ queryKey: keys.attention });
      void qc.invalidateQueries({ queryKey: keys.workspaces });
      void qc.invalidateQueries({ queryKey: keys.updates });
      void qc.invalidateQueries({ queryKey: keys.apps });
      void qc.invalidateQueries({ queryKey: keys.activity });
      void qc.invalidateQueries({ queryKey: keys.agent });
  }
}

/**
 * Keeps the board live over server-sent events. The stream closes while the
 * tab is hidden, so an idle Sprite can sleep; on return everything refetches.
 */
export function useLiveEvents(enabled = true): LiveState {
  const qc = useQueryClient();
  const [state, setState] = useState<LiveState>("connecting");

  useEffect(() => {
    if (!enabled) return;
    let source: EventSource | null = null;
    let opened = false;

    const onMessage = (msg: MessageEvent<string>) => {
      const e = parse(msg.data);
      if (e) apply(qc, e);
    };
    const open = () => {
      if (source) return;
      setState("connecting");
      const s = new EventSource("/api/events");
      s.onopen = () => {
        setState("live");
        if (opened) void qc.invalidateQueries(); // catch up on what happened while away
        opened = true;
      };
      s.onerror = () => setState(s.readyState === EventSource.CLOSED ? "offline" : "connecting");
      for (const t of eventTypes) s.addEventListener(t, onMessage);
      source = s;
    };
    const close = () => {
      source?.close();
      source = null;
      setState("paused");
    };
    const onVisibility = () => (document.visibilityState === "visible" ? open() : close());

    open();
    document.addEventListener("visibilitychange", onVisibility);
    return () => {
      document.removeEventListener("visibilitychange", onVisibility);
      source?.close();
    };
  }, [qc, enabled]);

  return state;
}
