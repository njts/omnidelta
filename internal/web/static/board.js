// Drag a card to another column. The server records the move; the
// per-card "Move" form does the same without JavaScript.
(() => {
  const board = document.querySelector('[data-board]');
  const status = document.querySelector('[data-status]');
  if (!board) return;
  let dragged = null;

  const clearTargets = (keep) => {
    board.querySelectorAll('.drop-target').forEach((c) => {
      if (c !== keep) c.classList.remove('drop-target');
    });
  };

  board.addEventListener('dragstart', (e) => {
    const card = e.target.closest('[data-card]');
    if (!card) return;
    dragged = card;
    e.dataTransfer.effectAllowed = 'move';
    e.dataTransfer.setData('text/plain', card.dataset.card);
  });

  board.addEventListener('dragover', (e) => {
    const column = e.target.closest('[data-column]');
    if (!column || !dragged) return;
    e.preventDefault();
    clearTargets(column);
    column.classList.add('drop-target');
  });

  board.addEventListener('drop', async (e) => {
    const column = e.target.closest('[data-column]');
    if (!column || !dragged) return;
    e.preventDefault();
    clearTargets(null);
    const id = dragged.dataset.card;
    dragged = null;
    const res = await fetch(`/cards/${id}/move`, {
      method: 'POST',
      headers: { Accept: 'application/json' },
      body: new URLSearchParams({ column: column.dataset.column }),
    });
    if (res.ok) {
      window.location.reload();
    } else if (status) {
      status.textContent = `Move failed: ${await res.text()}`;
    }
  });

  board.addEventListener('dragend', () => {
    dragged = null;
    clearTargets(null);
  });
})();
