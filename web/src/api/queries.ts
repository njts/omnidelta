import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { AddItemRequest, Stack, Updates } from "./api.gen";
import type { Column, ItemState, SourceStatus } from "./model.gen";
import { client } from "./client";
import { moveInUpdates } from "../lib/board";

export const keys = {
  meta: ["meta"] as const,
  workspaces: ["workspaces"] as const,
  workspaceBoard: (workspaceId: number) => ["workspace-board", workspaceId] as const,
  attention: ["attention"] as const,
  stack: (workspaceId: number) => ["stack", workspaceId] as const,
  githubApp: ["github-app"] as const,
  connections: ["connections"] as const,
  apps: ["apps"] as const,
  app: (owner: string, repo: string) => ["app", owner.toLowerCase(), repo.toLowerCase()] as const,
  updates: ["updates"] as const,
  board: ["updates", "closed"] as const, // the updates with the ones closed lately, for the board
  activity: ["activity"] as const,
  agent: ["agent"] as const,
  agentSettings: ["agent-settings"] as const,
  fly: ["fly"] as const,
  flyApps: ["fly-apps"] as const,
};

export const useMeta = () => useQuery({ queryKey: keys.meta, queryFn: client.meta, staleTime: Infinity });

export const useWorkspaces = () => useQuery({ queryKey: keys.workspaces, queryFn: client.workspaces });

export const useBoard = (workspaceId: number) =>
  useQuery({ queryKey: keys.workspaceBoard(workspaceId), queryFn: () => client.board(workspaceId) });

export const useAttention = () => useQuery({ queryKey: keys.attention, queryFn: client.attention });

export function useCreateWorkspace() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (repo: string) => client.createWorkspace({ repo }),
    onSuccess: () => qc.invalidateQueries({ queryKey: keys.workspaces }),
  });
}

/** A workspace's stack. While the repo is being read it polls as well, in case an event is missed. */
export const useStack = (workspaceId: number, enabled = true) =>
  useQuery({
    queryKey: keys.stack(workspaceId),
    queryFn: () => client.stack(workspaceId),
    enabled: enabled && workspaceId > 0,
    refetchInterval: (q) => (q.state.data?.workspace.mapState === "mapping" ? 2000 : false),
  });

/** Reads the repo again at the head of its default branch. */
export function useMapStack(workspaceId: number) {
  const qc = useQueryClient();
  const key = keys.stack(workspaceId);
  return useMutation({
    mutationFn: () => client.mapStack(workspaceId),
    onSuccess: () => {
      const previous = qc.getQueryData<Stack>(key);
      if (previous) qc.setQueryData<Stack>(key, { ...previous, workspace: { ...previous.workspace, mapState: "mapping" } });
      void qc.invalidateQueries({ queryKey: key });
    },
  });
}

export function useAddItem(workspaceId: number) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (req: AddItemRequest) => client.addItem(workspaceId, req),
    onSuccess: () => qc.invalidateQueries({ queryKey: keys.stack(workspaceId) }),
  });
}

export interface ItemStateVars {
  itemId: number;
  state: ItemState;
}

interface SourceStatusVars {
  itemId: number;
  url: string;
  status: SourceStatus;
}

/** Records the owner's word on one of an item's sources; the item comes back as the server now sees it. */
export function useSetSourceStatus(workspaceId: number) {
  const qc = useQueryClient();
  const key = keys.stack(workspaceId);
  return useMutation({
    mutationFn: ({ itemId, url, status }: SourceStatusVars) => client.setSourceStatus(itemId, { url, status }),
    onSuccess: (item) => {
      const previous = qc.getQueryData<Stack>(key);
      if (previous) {
        qc.setQueryData<Stack>(key, { ...previous, items: previous.items.map((it) => (it.id === item.id ? item : it)) });
      }
    },
    onSettled: () => qc.invalidateQueries({ queryKey: key }),
  });
}

/** Removes or restores an item at once on screen, then on the server; undoes it if the server refuses. */
export function useSetItemState(workspaceId: number) {
  const qc = useQueryClient();
  const key = keys.stack(workspaceId);
  return useMutation({
    mutationFn: ({ itemId, state }: ItemStateVars) => client.setItemState(itemId, { state }),
    onMutate: async ({ itemId, state }: ItemStateVars) => {
      await qc.cancelQueries({ queryKey: key });
      const previous = qc.getQueryData<Stack>(key);
      if (previous) {
        qc.setQueryData<Stack>(key, {
          ...previous,
          items: previous.items.map((it) => (it.id === itemId ? { ...it, state } : it)),
        });
      }
      return { previous };
    },
    onError: (_err, _vars, ctx) => {
      if (ctx?.previous) qc.setQueryData<Stack>(key, ctx.previous);
    },
    onSettled: () => qc.invalidateQueries({ queryKey: key }),
  });
}

export function useConfirmStack(workspaceId: number) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => client.confirmStack(workspaceId),
    onSuccess: (stack) => {
      qc.setQueryData<Stack>(keys.stack(workspaceId), stack);
      void qc.invalidateQueries({ queryKey: keys.workspaceBoard(workspaceId) });
      void qc.invalidateQueries({ queryKey: keys.workspaces });
    },
  });
}

/** Forgets the sources found for a workspace's items and looks for them again. */
export function useRefreshSources(workspaceId: number) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => client.refreshSources(workspaceId),
    onSuccess: () => qc.invalidateQueries({ queryKey: keys.stack(workspaceId) }),
  });
}

/** Drafts a card's fix again, after a run that failed. */
export function useFixCard(workspaceId: number) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (cardId: number) => client.fixCard(cardId),
    onSettled: () => qc.invalidateQueries({ queryKey: keys.workspaceBoard(workspaceId) }),
  });
}

/** Who opens pull requests, and how to give Omnidelta its own GitHub App. */
export const useGitHubApp = () => useQuery({ queryKey: keys.githubApp, queryFn: client.githubApp, staleTime: 0 });

/** What Omnidelta can use: each connector and credential, checked on the Sprite. */
export const useConnections = () =>
  useQuery({ queryKey: keys.connections, queryFn: client.connections, staleTime: 60_000, retry: false });

/** Checks every connection again, now. */
export function useCheckConnections() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: client.checkConnections,
    onSuccess: (data) => qc.setQueryData(keys.connections, data),
  });
}

/** The user's repos as apps, with whether each is watched, updates itself, and runs on Fly.io. */
export const useApps = () => useQuery({ queryKey: keys.apps, queryFn: () => client.apps() });

export const useApp = (owner: string, repo: string) =>
  useQuery({ queryKey: keys.app(owner, repo), queryFn: () => client.app(owner, repo) });

/** Every watched app's open updates. */
export const useUpdates = () => useQuery({ queryKey: keys.updates, queryFn: () => client.updates() });

/** Every watched app's open updates and those closed lately, for the board. */
export const useBoardUpdates = (enabled = true) =>
  useQuery({ queryKey: keys.board, queryFn: () => client.updates(true), enabled });

export const useActivity = () => useQuery({ queryKey: keys.activity, queryFn: client.activity });

/** The agent's settings. */
export const useAgentSettings = () => useQuery({ queryKey: keys.agentSettings, queryFn: client.agentSettings });

/** Changes the agent's settings at once on screen, then on the server; puts them back if it refuses. */
export function useSetAgentSettings() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: client.setAgentSettings,
    onMutate: async (next: import("./model.gen").AgentSettings) => {
      await qc.cancelQueries({ queryKey: keys.agentSettings });
      const before = qc.getQueryData<import("./model.gen").AgentSettings>(keys.agentSettings);
      qc.setQueryData(keys.agentSettings, next);
      return { before };
    },
    onError: (_err, _next, ctx) => {
      if (ctx?.before) qc.setQueryData(keys.agentSettings, ctx.before);
    },
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: keys.agentSettings });
      void qc.invalidateQueries({ queryKey: keys.agent });
    },
  });
}

/** Has the agent read every source now, whenever it last did. */
export function useCheckNow() {
  const qc = useQueryClient();
  return useMutation({ mutationFn: client.checkNow, onSettled: () => qc.invalidateQueries({ queryKey: keys.agent }) });
}

/** What the agent watches, when it checks, and its week; refreshed each minute and on every event. */
export const useAgent = () => useQuery({ queryKey: keys.agent, queryFn: client.agent, refetchInterval: 60_000 });

export const useFly = () => useQuery({ queryKey: keys.fly, queryFn: client.fly });

export const useFlyApps = (enabled: boolean) =>
  useQuery({ queryKey: keys.flyApps, queryFn: client.flyApps, enabled, staleTime: 60_000, retry: false });

export interface AppChangeVars {
  owner: string;
  repo: string;
  change: import("./api.gen").AppChange;
}

/** Flips Watch or Auto-update, or links a Fly.io app, at once on screen; puts it back if the server refuses. */
export function useChangeApp() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ owner, repo, change }: AppChangeVars) => client.changeApp(owner, repo, change),
    onMutate: async ({ owner, repo, change }) => {
      await qc.cancelQueries({ queryKey: keys.apps });
      const before = qc.getQueryData<import("./api.gen").Apps>(keys.apps);
      if (before) {
        qc.setQueryData<import("./api.gen").Apps>(keys.apps, {
          ...before,
          apps: before.apps.map((a) => (a.repo.owner === owner && a.repo.name === repo ? applyChange(a, change) : a)),
        });
      }
      return { before };
    },
    onError: (_err, _vars, ctx) => {
      if (ctx?.before) qc.setQueryData(keys.apps, ctx.before);
    },
    onSuccess: (app, { owner, repo }) => {
      qc.setQueryData(keys.app(owner, repo), app);
    },
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: keys.apps });
      void qc.invalidateQueries({ queryKey: keys.updates });
    },
  });
}

function applyChange(a: import("./api.gen").App, c: import("./api.gen").AppChange): import("./api.gen").App {
  const ws = a.workspace;
  const watching = c.watching ?? (c.autoUpdate ? true : ws?.watching ?? false);
  const autoUpdate = c.autoUpdate ?? (c.watching === false ? false : ws?.autoUpdate ?? false);
  if (!ws) return a;
  return { ...a, workspace: { ...ws, watching, autoUpdate, flyApp: c.flyApp ?? ws.flyApp } };
}

export function useDeployApp() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ owner, repo, launch }: { owner: string; repo: string; launch: boolean }) =>
      launch ? client.launchApp(owner, repo) : client.deployApp(owner, repo),
    onSettled: (_d, _e, { owner, repo }) => {
      void qc.invalidateQueries({ queryKey: keys.apps });
      void qc.invalidateQueries({ queryKey: keys.app(owner, repo) });
    },
  });
}

export function useSetFly() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: client.setFly,
    onSuccess: (st) => {
      qc.setQueryData(keys.fly, st);
      void qc.invalidateQueries({ queryKey: keys.apps });
      void qc.invalidateQueries({ queryKey: keys.connections });
    },
  });
}

export type CardAction = "update" | "skip" | "retry" | "restore" | "done" | "move";

export interface CardActionVars {
  cardId: number;
  action: CardAction;
  column?: Column; // where "restore" and "move" put it
}

const actionColumn: Record<Exclude<CardAction, "retry">, Column> = {
  update: "do_it",
  skip: "dismissed",
  restore: "new",
  done: "done",
  move: "new",
};

/**
 * Starts an update, skips it, marks it done, tries it again, brings it
 * back or moves it, and refreshes every list it shows in. The board shows
 * the move at once and puts it back if the server refuses.
 */
export function useCardAction() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ cardId, action, column }: CardActionVars) =>
      action === "retry" ? client.fixCard(cardId) : client.moveCard(cardId, { column: column ?? actionColumn[action] }),
    onMutate: async ({ cardId, action, column }: CardActionVars) => {
      if (action === "retry") return { before: undefined };
      await qc.cancelQueries({ queryKey: keys.board });
      const before = qc.getQueryData<Updates>(keys.board);
      if (before) qc.setQueryData<Updates>(keys.board, moveInUpdates(before, cardId, column ?? actionColumn[action]));
      return { before };
    },
    onError: (_err, _vars, ctx) => {
      if (ctx?.before) qc.setQueryData(keys.board, ctx.before);
    },
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: keys.updates });
      void qc.invalidateQueries({ queryKey: keys.apps });
      void qc.invalidateQueries({ queryKey: ["app"] });
      void qc.invalidateQueries({ queryKey: keys.activity });
    },
  });
}

/** The public page's data: from this install's API for a preview, or from the page's own Sprite. */
export const useLive = (path: "/api/live" | "/live.json") =>
  useQuery({ queryKey: ["live", path] as const, queryFn: () => client.live(path), refetchInterval: 30_000 });

/** Which apps the public page shows, its Sprite, and how its last push went. */
export const useLiveSettings = () =>
  useQuery({ queryKey: ["live-settings"] as const, queryFn: client.liveSettings, refetchInterval: 30_000 });

/** Saves the public page's apps and Sprite, and pushes the page. */
export function useSetLiveSettings() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: client.setLiveSettings,
    onSuccess: (st) => {
      qc.setQueryData(["live-settings"], st);
      void qc.invalidateQueries({ queryKey: ["live"] });
    },
  });
}

/** Opens the public page's Sprite to anyone, or closes it to your organization. */
export function useSetLivePublic() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: client.setLivePublic,
    onSuccess: (st) => qc.setQueryData(["live-settings"], st),
  });
}
