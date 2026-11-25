/** Text with the first occurrence of match marked. React escapes both parts. */
export function Highlight({ text, match }: { text: string; match?: string | undefined }) {
  const i = match ? text.indexOf(match) : -1;
  if (!match || i < 0) return <>{text}</>;
  return (
    <>
      {text.slice(0, i)}
      <mark>{match}</mark>
      {text.slice(i + match.length)}
    </>
  );
}
