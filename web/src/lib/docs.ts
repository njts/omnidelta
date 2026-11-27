// The docs: the Markdown files in the repo's docs folder and INSTALL.md,
// read at build time. GitHub shows the same files, so links between them
// are written as file names and resolved here to the app's own routes.
import autoUpdate from "../../../docs/auto-update.md?raw";
import faq from "../../../docs/faq.md?raw";
import howItWorks from "../../../docs/how-it-works.md?raw";
import judgments from "../../../docs/judgments.md?raw";
import overview from "../../../docs/README.md?raw";
import reportOnly from "../../../docs/report-only.md?raw";
import sprites from "../../../docs/sprites.md?raw";
import install from "../../../INSTALL.md?raw";

/** Where the files live, to read or change one on GitHub. */
export const repoURL = "https://github.com/njts/omnidelta";

export interface DocPage {
  slug: string; // its route under /docs; empty for the overview
  title: string; // as the index lists it
  file: string; // its path in the repo
  md: string;
}

export interface DocGroup {
  label: string;
  pages: DocPage[];
}

export const docGroups: DocGroup[] = [
  {
    label: "Using it",
    pages: [
      { slug: "", title: "Overview", file: "docs/README.md", md: overview },
      { slug: "how-it-works", title: "How it works", file: "docs/how-it-works.md", md: howItWorks },
      { slug: "judgments", title: "How sure it is", file: "docs/judgments.md", md: judgments },
      { slug: "auto-update", title: "Auto-update and deploys", file: "docs/auto-update.md", md: autoUpdate },
      { slug: "report-only", title: "Someone else's repo", file: "docs/report-only.md", md: reportOnly },
      { slug: "faq", title: "Questions", file: "docs/faq.md", md: faq },
    ],
  },
  {
    label: "Running it",
    pages: [
      { slug: "install", title: "Install", file: "INSTALL.md", md: install },
      { slug: "sprites", title: "Sprites and connectors", file: "docs/sprites.md", md: sprites },
    ],
  },
];

export const docPages: DocPage[] = docGroups.flatMap((g) => g.pages);

export const docPath = (p: DocPage) => (p.slug ? `/docs/${p.slug}` : "/docs");

// The images the docs show, by file name: screenshots and diagrams.
const images = import.meta.glob("../../../docs/*.{png,svg}", { eager: true, query: "?url", import: "default" }) as Record<string, string>;
const imageByName = new Map(Object.entries(images).map(([path, url]) => [path.split("/").pop() ?? path, url]));

/** The URL of an image a doc names by its file name; undefined for any other. */
export function docImage(src: string): string | undefined {
  if (/^[a-z]+:/i.test(src)) return undefined;
  return imageByName.get(src.split("/").pop() ?? src);
}

/**
 * Where a link in a doc leads: another doc becomes its route, with its
 * anchor; a file elsewhere in the repo opens on GitHub; a web address is
 * left as it is, to open apart from the app.
 */
export function docLink(href: string, from: DocPage): { to: string; external: boolean } {
  if (href.startsWith("#")) return { to: href, external: false };
  if (/^[a-z]+:/i.test(href)) return { to: href, external: true };
  const [path = "", hash] = href.split("#");
  const base = from.file.includes("/") ? from.file.slice(0, from.file.lastIndexOf("/") + 1) : "";
  const file = normalize(base + path);
  const page = docPages.find((p) => p.file === file);
  if (page) return { to: docPath(page) + (hash ? `#${hash}` : ""), external: false };
  return { to: `${repoURL}/blob/main/${file}${hash ? `#${hash}` : ""}`, external: true };
}

// "docs/../INSTALL.md" as "INSTALL.md".
function normalize(path: string): string {
  const out: string[] = [];
  for (const part of path.split("/")) {
    if (part === "" || part === ".") continue;
    if (part === "..") out.pop();
    else out.push(part);
  }
  return out.join("/");
}
