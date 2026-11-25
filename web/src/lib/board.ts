import type { Board } from "../api/api.gen";
import type { Card, Column, Verdict } from "../api/model.gen";

const verdictRank: Record<Verdict, number> = { breaking: 0, act_by_date: 1, worth_implementing: 2, ignore: 3 };

/** Board order, the same as the server's: most urgent verdict, then nearest deadline, then oldest. */
export function boardOrder(a: Card, b: Card): number {
  const v = verdictRank[a.verdict] - verdictRank[b.verdict];
  if (v !== 0) return v;
  if (a.deadline && b.deadline && a.deadline !== b.deadline) return a.deadline < b.deadline ? -1 : 1;
  if (a.deadline && !b.deadline) return -1;
  if (!a.deadline && b.deadline) return 1;
  return a.id - b.id;
}

/** Find a card and the column it sits in. */
export function findCard(board: Board, cardId: number): { card: Card; column: Column } | undefined {
  for (const col of board.columns) {
    const card = col.cards.find((c) => c.id === cardId);
    if (card) return { card, column: col.key };
  }
  return undefined;
}

/** The board with one card moved to another column, in board order. Used for optimistic updates. */
export function moveCardInBoard(board: Board, cardId: number, to: Column): Board {
  const found = findCard(board, cardId);
  if (!found || found.column === to) return board;
  const moved: Card = { ...found.card, column: to };
  return {
    ...board,
    columns: board.columns.map((col) => {
      if (col.key === found.column) return { ...col, cards: col.cards.filter((c) => c.id !== cardId) };
      if (col.key === to) return { ...col, cards: [...col.cards, moved].sort(boardOrder) };
      return col;
    }),
  };
}
