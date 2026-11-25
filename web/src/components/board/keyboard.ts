import { KeyboardCode, type KeyboardCoordinateGetter } from "@dnd-kit/core";

/**
 * Keyboard dragging between columns: Left and Right jump the card to the
 * neighbouring column that takes it, instead of nudging it a few pixels.
 * Up and Down do nothing, because the order inside a column is set by
 * urgency.
 */
export const columnCoordinates: KeyboardCoordinateGetter = (event, { currentCoordinates, context }) => {
  const step = event.code === KeyboardCode.Right ? 1 : event.code === KeyboardCode.Left ? -1 : 0;
  if (step === 0) {
    if (event.code === KeyboardCode.Up || event.code === KeyboardCode.Down) event.preventDefault();
    return undefined;
  }
  event.preventDefault();
  const { collisionRect, droppableRects, droppableContainers } = context;
  if (!collisionRect) return undefined;

  const columns = droppableContainers
    .getEnabled()
    .flatMap((c) => {
      const rect = droppableRects.get(c.id);
      return rect ? [rect] : [];
    })
    .sort((a, b) => a.left - b.left);
  const centre = collisionRect.left + collisionRect.width / 2;
  const target = step > 0 ? columns.find((r) => r.left > centre) : [...columns].reverse().find((r) => r.left + r.width < centre);
  if (!target) return undefined;
  // Keep the card's height on the page, inside the column it lands in.
  const y = Math.min(Math.max(currentCoordinates.y, target.top), target.top + Math.max(0, target.height - collisionRect.height));
  return { x: target.left + (target.width - collisionRect.width) / 2, y };
};
