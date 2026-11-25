import markSvg from "../../../assets/mark-mono.svg?raw";

// The single-colour mark from the brand assets, made decorative and sized by CSS.
// It takes the text colour (fill="currentColor"). The file is ours, not user input.
const inline = markSvg
  .replace(/\s(width|height|role|aria-label)="[^"]*"/g, "")
  .replace(/<title>[^<]*<\/title>/, "")
  .replace("<svg ", '<svg class="mark" aria-hidden="true" focusable="false" ');

export function Mark() {
  return <span className="mark-wrap" dangerouslySetInnerHTML={{ __html: inline }} />;
}
