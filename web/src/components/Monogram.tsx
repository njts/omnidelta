/** An app's two letters: the first of its first two words, or its first two. "omnidelta-demo" → OD. */
export function monogramOf(name: string): string {
  const words = name.split(/[^A-Za-z0-9]+/).filter(Boolean);
  const first = words[0] ?? "";
  const letters = words.length >= 2 ? first.charAt(0) + (words[1] ?? "").charAt(0) : first.slice(0, 2);
  return (letters || "?").toUpperCase();
}

/**
 * An app in a square, so it can be told apart at a glance: ink for the
 * user's own repos, an outline for repos of others watched in report-only
 * mode. The name always shows beside it; the square is decoration.
 */
export function Monogram({ name, theirs = false, large = false }: { name: string; theirs?: boolean; large?: boolean }) {
  const cls = ["monogram", large && "monogram-large", theirs && "is-theirs"].filter(Boolean).join(" ");
  return (
    <span className={cls} aria-hidden="true">
      {monogramOf(name)}
    </span>
  );
}
