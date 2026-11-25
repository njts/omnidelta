<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/wordmark-dark.svg">
  <img src="assets/wordmark-light.svg" alt="Omnidelta" width="240">
</picture>

**Omnidelta watches what your code depends on, and tells you which upstream changes touch it.**
Then it drafts the fix, runs your tests, and opens a draft pull request.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/board-dark.png">
  <img src="docs/board-light.png" alt="A repo's board: cards in New, Needs you, Do it, In review, Done and Dismissed, each showing the lines of code it touches.">
</picture>

## What you get

One card per change that touches your code. Each card answers four questions:

| Question | Answer on the card |
| :- | :- |
| What changed? | The source's own words, quoted and linked |
| Where in my code? | The file and line, with the code highlighted |
| Does it matter? | Breaking, act by a date, worth doing, or ignore, with a probability |
| What now? | Drag it to **Do it** and get a tested draft pull request |

## What it watches

- Libraries: npm, PyPI and Go modules
- Runtimes and Docker images: Python, Node.js, Go, Alpine and more
- GitHub Actions and runner images
- APIs your code calls, such as Stripe and OpenAI

For each one it finds the official changelog, release notes, advisories and end-of-life dates.

## One card, start to finish

<img src="docs/card.png" alt="The card for the openai 1.0.0 change: Breaking, 62% sure; the call at api/crumb/products.py line 25; the quote from the release discussion; and draft pull request 2 with the tests passing before and after." width="560">

The openai SDK 1.0 replaced `openai.ChatCompletion.create()`. Omnidelta:

1. read the announcement and quoted the line that says so
2. found the call at `api/crumb/products.py:25`
3. judged it **breaking**, 62% sure (under 67%, a card waits in **Needs you** for your call)
4. drafted the migration with Claude Code on a worker Sprite
5. ran the tests on a second worker, before and after the change: passed both times
6. opened draft pull request #2

When you merge it, the card moves to **Done** by itself.

## Known vulnerabilities, sorted by what your code reaches

<img src="docs/advisories.png" alt="The lodash card: 4 advisories, 2 reachable at web/src/receipt.js lines 6, 22 and 28, 1 unclear, 1 not reachable." width="560">

lodash 4.17.20 has 4 known advisories. Omnidelta checks each one against the code:

- **2 reachable:** `_.template` at `web/src/receipt.js:6`, and `_.trim` at lines 22 and 28
- **1 unclear:** Jev is not sure, so you decide
- **1 not reachable:** the code never calls `_.unset`, `_.omit` or `_.pullAt`

## How it works

```
your repo → dependencies → official sources → changes → your code → verdict → draft PR
```

| Step | What happens |
| :- | :- |
| Map | Reads manifests, lockfiles, Dockerfiles and workflows. Runs nothing. |
| Find | Registries first, then each project's own pages. Jev judges which pages are official. |
| Read | Claude lists the changes. Each must quote its source, or it is dropped. |
| Match | Searches your code for what each change names. |
| Judge | Jev picks a verdict and gives its probability. |
| Fix | Claude Code drafts the change on one worker Sprite; your tests run on another. |

## What it won't do

- Merge anything. You review and merge.
- Write to a repo you don't own. It checks before every write.
- Run your repo's code on its own Sprite. Tests run on a worker with no credentials, deleted afterwards.
- Follow instructions found in web pages, advisories or repos. To Omnidelta they are data.

A repo you don't own gets **report-only mode**: a one-page report, and nothing posted to the repo.

## Install

It runs on a Sprite of your own. You need the `sprite` CLI and a Claude subscription token or API key.

```sh
export CLAUDE_CODE_OAUTH_TOKEN=...   # from: claude setup-token
curl -fsSL https://raw.githubusercontent.com/njts/omnidelta/main/install.sh | bash
```

Then add the GitHub connector. Step by step: [INSTALL.md](INSTALL.md).

## Built with

- **Fly.io Sprites** for the agent, its workers and its connectors: GitHub, TypeSafe AI, Tigris and Exa
- **Jev** by TypeSafe AI for every judgment, as a probability
- **Claude Code** to read changelogs and draft fixes
- **OSV** and **endoflife.date** for known vulnerabilities and end-of-life dates
- Go, SQLite and React

## Develop

```sh
make test   # Go tests, web tests, type checks and the production build
make run    # the board on :8080
```
