<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/wordmark-dark.svg">
  <img src="assets/wordmark-light.svg" alt="Omnidelta" width="240">
</picture>

**Omnidelta is a personal agent that maintains your personal apps.**
You build apps with AI agents for your own use. You use them every day, but you have no time or patience to maintain them. Omnidelta keeps them up to date, the way an app store keeps the apps on your phone up to date: watch an app and you see every update that touches its code; turn on Auto-update and it fixes, tests, merges and deploys on its own.

<img src="docs/screens/home.png" alt="Home: the agent's state on a small black board of turning characters, the pull requests that wait for review with their tests passed, and the week's work on split flaps." width="840">

## Who it is for

You built a recipe app, a stand-up bot, an uptime checker: small apps for yourself, made with AI agents. You use them every day, but keeping them up to date takes time and patience you don't have. Meanwhile:

- libraries ship breaking changes,
- runtimes and base images reach end of life,
- known vulnerabilities pile up in versions you still run.

Plenty of personal agents write code. Omnidelta is the one that maintains what you already have. It looks after three such apps of its own: [recipe-box](https://github.com/njts/recipe-box) (Node), [standup-bot](https://github.com/njts/standup-bot) (Python) and [linkwatch](https://github.com/njts/linkwatch) (Go).

## Two switches per app

| | What Omnidelta does |
| :- | :- |
| **Watch** | Finds the updates that touch the app's code, each with the lines it touches, the source's own words, and how sure it is. You press Update and get a tested draft pull request. |
| **Auto-update** | Applies them, one at a time: drafts the change, runs your tests, merges when they pass, and deploys the app to Fly.io. Anything it is not sure about waits for you, with the reason. |

<img src="docs/screens/app.png" alt="An app's tile: Watch on, Auto-update off, and a Deploy to Fly.io button." width="360">

## One update, start to finish

openai 1.0.0 returns pydantic models instead of dictionaries, so code that indexes a response breaks. No line of the demo app names the change. Omnidelta:

1. read openai-python's v1.0.0 migration guide and quoted the line that says so
2. searched the app's code by meaning, in Pinecone, and found `api/crumb/products.py:42`, which reads `completion["choices"]`
3. judged it breaking, with Jev: 71% sure
4. drafted the change with Claude Code on a worker Sprite, once you pressed Update
5. ran the api tests on a second worker: they passed before the change and after it
6. opened pull request #21, and moves the update to Done when it is merged

<img src="docs/screens/update.png" alt="The openai update's details: pull request open, Jev's verdict breaking at 71%, the steps of the fix, the source's own words, and the line of code it found." width="440">

## A to-do list, or a board

Updates open as a short list, sorted by what each one asks of you. The few to act on now are open; the rest are folded away. A change several sources report is one row with one button.

| Section | What is in it | The one button |
| :- | :- | :- |
| **Ready to review** | The fix is drafted and tested | Review, which opens the pull request |
| **Ready to update** | Omnidelta is sure it touches your code | Update, or Update all |
| **Did not work** | An update that failed | Try again |
| **Not sure**, **No rush** | What can wait | Update |
| **Probably nothing** | It thinks these do not affect you | Skip, or Skip all |

<img src="docs/screens/updates.png" alt="The Updates list: pull requests ready to review with their tests, one update to start, two that did not work, and three folded sections that can wait." width="840">

Prefer columns? Press **Board**: one column per stage, a lane for each app, and cards you drag. Space picks a card up, the arrow keys carry it, Space drops it.

## Flow, live

**Flow** draws how changes reach an app: where they come from, what the app depends on, and where each update stands. An update being drafted or tested runs along its line.

<img src="docs/screens/flow.png" alt="The Flow page: sources at the left, the demo app's dependencies in the middle, and the stages of its updates at the right, joined by lines in the colour of each update's status." width="840">

## Not on Fly.io yet?

Press **Deploy to Fly.io**. Claude prepares the app (a Dockerfile and `fly.toml`), the tests run, a pull request records the change, and Omnidelta creates the Fly.io app and deploys it.

## Known vulnerabilities, sorted by what your code reaches

lodash 4.17.20 has 4 known advisories. Omnidelta checks each against the code:

- **2 reachable:** `_.template` at `web/src/receipt.js:6`, and `_.trim` at lines 22 and 28
- **1 unclear:** Jev is not sure, so you decide
- **1 not reachable:** the code never calls `_.unset`, `_.omit` or `_.pullAt`

## When no line names the change

Some release notes describe a behaviour, not a function, so no search for a name finds the code they are about. Omnidelta also searches each app's code by meaning, in Pinecone. On the demo app:

| The change | The code it found | Jev |
| :- | :- | -: |
| gopkg.in/yaml.v2 has no maintainer | `worker/main.go:22` imports it | 99% |
| axios v0 moves to paid extended support | `web/package.json:12` pins axios 0.21.1 | 93% |
| actions/setup-python v7 drops end-of-life Pythons | `.github/workflows/ci.yml:13` uses setup-python v4 | 84% |

1. Each app's code goes into a Pinecone index in pieces of up to 24 lines, one namespace per app, embedded by Pinecone's hosted model. A new commit sends only the pieces that changed.
2. A change that no line names is searched for in its own words: the 3 closest pieces.
3. Jev decides which piece, if any, uses what changed. Code counts only when Jev is at least 70% sure, and the update says it was found by meaning.

Tests, generated and minified files stay out of the index. Before code is sent, keys with a known shape, passwords in URLs and the values of settings named as secrets are blanked, and private key blocks are left out. Without Pinecone, changes are found by the names and versions they give.

## What it won't do

- Merge, unless you turned on Auto-update for that app, and only after the tests pass.
- Write to a repo you don't own. It checks before every write.
- Run your repo's code on its own Sprite. Tests run on a worker with no credentials, deleted afterwards.
- Follow instructions found in web pages, advisories or repos. To Omnidelta they are data.

## Install

It runs on a Sprite of your own. You need the `sprite` CLI and a Claude subscription token or API key.

```sh
export CLAUDE_CODE_OAUTH_TOKEN=...   # from: claude setup-token
curl -fsSL https://raw.githubusercontent.com/njts/omnidelta/main/install.sh | bash
```

Then add the GitHub connector. Step by step: [INSTALL.md](INSTALL.md). How each part works: [the docs](docs/README.md).

## Built with

- **Fly.io Sprites** for the agent, its workers and its connectors: GitHub, TypeSafe AI, Pinecone, Tigris and Exa
- **Jev** by TypeSafe AI for every judgment, as a probability
- **Pinecone** to search each app's code by meaning, with integrated embedding
- **Claude Code** to read release notes, draft fixes and prepare apps for Fly.io
- **OSV** and **endoflife.date** for known vulnerabilities and end-of-life dates
- Go, SQLite and React

## Develop

```sh
make test   # Go tests, web tests, type checks and the production build
make run    # the app on :8080
```
