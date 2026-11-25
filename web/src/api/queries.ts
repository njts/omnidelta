import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { Board } from "./api.gen";
import type { Column } from "./model.gen";
import { client } from "./client";
import { moveCardInBoard } from "../lib/board";

export const keys = {
  meta: ["meta"] as const,
  workspaces: ["workspaces"] as const,
  board: (workspaceId: number) => ["board", workspaceId] as const,
  attention: ["attention"] as const,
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
