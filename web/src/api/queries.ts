import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { AddItemRequest, Board, Stack } from "./api.gen";
import type { Column, ItemState } from "./model.gen";
import { client } from "./client";
import { moveCardInBoard } from "../lib/board";

export const keys = {
  meta: ["meta"] as const,
  workspaces: ["workspaces"] as const,
  board: (workspaceId: number) => ["board", workspaceId] as const,
  attention: ["attention"] as const,
  stack: (workspaceId: number) => ["stack", workspaceId] as const,
  githubApp: ["github-app"] as const,
  connections: ["connections"] as const,
};

export const useMeta = () => useQuery({ queryKey: keys.meta, queryFn: client.meta, staleTime: Infinity });

export const useWorkspaces = () => useQuery({ queryKey: keys.workspaces, queryFn: client.workspaces });

export const useBoard = (workspaceId: number) =>
  useQuery({ queryKey: keys.board(workspaceId), queryFn: () => client.board(workspaceId) });

export const useAttention = () => useQuery({ queryKey: keys.attention, queryFn: client.attention });

export function useCreateWorkspace() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (repo: string) => client.createWorkspace({ repo }),
    onSuccess: () => qc.invalidateQueries({ queryKey: keys.workspaces }),
  });
}

export interface MoveVars {
  cardId: number;
  column: Column;
}

/** Moves a card at once on screen, then on the server; puts it back if the server refuses. */
export function useMoveCard(workspaceId: number) {
  const qc = useQueryClient();
  const key = keys.board(workspaceId);
  return useMutation({
    mutationFn: ({ cardId, column }: MoveVars) => client.moveCard(cardId, { column }),
    onMutate: async ({ cardId, column }: MoveVars) => {
      await qc.cancelQueries({ queryKey: key });
      const previous = qc.getQueryData<Board>(key);
      if (previous) qc.setQueryData<Board>(key, moveCardInBoard(previous, cardId, column));
      return { previous };
    },
    onError: (_err, _vars, ctx) => {
      if (ctx?.previous) qc.setQueryData<Board>(key, ctx.previous);
    },
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: key });
      void qc.invalidateQueries({ queryKey: keys.attention });
      void qc.invalidateQueries({ queryKey: keys.workspaces });
    },
  });
}

/** A workspace's stack. While the repo is being read it polls as well, in case an event is missed. */
export const useStack = (workspaceId: number) =>
  useQuery({
    queryKey: keys.stack(workspaceId),
    queryFn: () => client.stack(workspaceId),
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
      void qc.invalidateQueries({ queryKey: keys.board(workspaceId) });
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
    onSettled: () => qc.invalidateQueries({ queryKey: keys.board(workspaceId) }),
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
