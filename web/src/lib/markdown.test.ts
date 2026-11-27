import { describe, expect, it } from "vitest";
import { parseInline, parseMarkdown, plainText, slugOf } from "./markdown";

describe("slugOf", () => {
  it("gives a heading the id GitHub gives it", () => {
    expect(slugOf("What it won't do")).toBe("what-it-wont-do");
    expect(slugOf("2. Add the connectors (a person does this)")).toBe("2-add-the-connectors-a-person-does-this");
    expect(slugOf("Jev, by TypeSafe AI")).toBe("jev-by-typesafe-ai");
  });
});

describe("parseInline", () => {
  it("reads code, links, images, strong and emphasis", () => {
    expect(parseInline("Run `make test`, see [How it works](how-it-works.md) and **Watch** *first*.")).toEqual([
      { t: "text", v: "Run " },
      { t: "code", v: "make test" },
      { t: "text", v: ", see " },
      { t: "link", href: "how-it-works.md", c: [{ t: "text", v: "How it works" }] },
      { t: "text", v: " and " },
      { t: "strong", c: [{ t: "text", v: "Watch" }] },
      { t: "text", v: " " },
      { t: "em", c: [{ t: "text", v: "first" }] },
      { t: "text", v: "." },
    ]);
    expect(parseInline("![The flow](flow.png)")).toEqual([{ t: "image", alt: "The flow", src: "flow.png" }]);
  });
  it("leaves stars and underscores inside words alone", () => {
    expect(plainText(parseInline("snake_case and 2*3*4 stay"))).toBe("snake_case and 2*3*4 stay");
    expect(parseInline("`a*b*c`")).toEqual([{ t: "code", v: "a*b*c" }]);
  });
});

describe("parseMarkdown", () => {
  it("reads headings, paragraphs, code and rules", () => {
    const doc = parseMarkdown("# Title\n\nOne line\nand its wrap.\n\n```sh\nmake test\n```\n\n---\n\n## Title\n");
    expect(doc).toEqual([
      { t: "heading", level: 1, id: "title", text: "Title", c: [{ t: "text", v: "Title" }] },
      { t: "para", c: [{ t: "text", v: "One line and its wrap." }] },
      { t: "code", lang: "sh", v: "make test" },
      { t: "rule" },
      { t: "heading", level: 2, id: "title-1", text: "Title", c: [{ t: "text", v: "Title" }] },
    ]);
  });
  it("reads a table with its alignment", () => {
    const [table] = parseMarkdown("| The change | Jev |\n| :- | -: |\n| yaml.v2 | 99% |\n| axios | 93% |\n");
    expect(table).toMatchObject({ t: "table", align: ["left", "right"] });
    if (table?.t !== "table") throw new Error("no table");
    expect(table.head.map(plainText)).toEqual(["The change", "Jev"]);
    expect(table.rows.map((r) => r.map(plainText))).toEqual([
      ["yaml.v2", "99%"],
      ["axios", "93%"],
    ]);
  });
  it("reads lists, nested items and wrapped lines", () => {
    const [list, after] = parseMarkdown(
      "- One Claude credential:\n  - a subscription token, or\n  - a Console API key.\n- A GitHub account,\n  wrapped.\n\nAfter.\n",
    );
    if (list?.t !== "list") throw new Error("no list");
    expect(list.ordered).toBe(false);
    expect(list.items.map((it) => plainText(it.c))).toEqual(["One Claude credential:", "A GitHub account, wrapped."]);
    expect(list.items[0]?.sub?.items.map((it) => plainText(it.c))).toEqual(["a subscription token, or", "a Console API key."]);
    expect(after).toEqual({ t: "para", c: [{ t: "text", v: "After." }] });
  });
  it("numbers an ordered list from its first item", () => {
    const [list] = parseMarkdown("3. read\n4. found\n");
    expect(list).toMatchObject({ t: "list", ordered: true, start: 3 });
  });
  it("reads quotes and images, and leaves HTML out", () => {
    const doc = parseMarkdown('<picture>\n  <img src="x.svg">\n</picture>\n\n> A quote\n> on two lines.\n\n![Architecture](architecture.svg)\n');
    expect(doc).toEqual([
      { t: "quote", c: [{ t: "para", c: [{ t: "text", v: "A quote on two lines." }] }] },
      { t: "image", alt: "Architecture", src: "architecture.svg" },
    ]);
  });
});
