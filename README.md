<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/wordmark-dark.svg">
  <img src="assets/wordmark-light.svg" alt="Omnidelta" width="240">
</picture>

**Omnidelta is a personal agent that maintains your personal apps.**
You build apps with AI agents for your own use. You use them every day, but you have no time or patience to maintain them. Omnidelta keeps them up to date, the way an app store keeps the apps on your phone up to date: watch an app and you see every update that touches its code; turn on Auto-update and it fixes, tests, merges and deploys on its own.

**[See it running](https://omnidelta-live-fbsi.sprites.app/)** · **[Watch the 90-second video](https://omnidelta-live-fbsi.sprites.app/media/demo.mp4)** · [How it works](docs/README.md) · [Install](#install)

<a href="https://omnidelta-live-fbsi.sprites.app/media/demo.mp4"><img src="docs/screens/video.png" alt="A frame of the video: the name Omnidelta on split flaps, over the line: a personal agent that maintains my personal apps. Select it to play the video." width="840"></a>

Built for [Fly.io Hacksgiving](https://fly.io/hacksgiving) 2026: a personal agent that lives on a Fly.io Sprite and does its work through Sprites connectors.

## Who it is for

You built a recipe app, a stand-up bot, an uptime checker: small apps for yourself, made with AI agents. You use them every day, but keeping them up to date takes time and patience you don't have. Meanwhile:

- libraries ship breaking changes,
- runtimes and base images reach end of life,
- known vulnerabilities pile up in versions you still run.

Plenty of personal agents write code. Omnidelta is the one that maintains what you already have.

## One update, start to finish

openai 1.0.0 returns pydantic models instead of dictionaries, so code that indexes a response breaks. No line of the demo app names the change. Omnidelta:

1. read openai-python's v1.0.0 migration guide and quoted the line that says so
2. searched the app's code by meaning, in Pinecone, and found `api/crumb/products.py:42`, which reads `completion["choices"]`
3. judged it breaking, with Jev: 71% sure
4. drafted the change with Claude Code on a worker Sprite, once you pressed Update
5. ran the api tests on a second worker: they passed before the change and after it
6. opened pull request #21, and moves the update to Done when it is merged

<img src="docs/screens/update.png" alt="The openai update's details: pull request open, Jev's verdict breaking at 71%, the steps of the fix, the source's own words, and the line of code it found." width="440">

## Built on Fly.io Sprites

Everything runs on Sprites, and each partner does one job.

| | What it does here |
| :- | :- |
| **Fly.io Sprite** | The agent's home: one Go binary as a service, with its SQLite database on the Sprite's own disk. It sleeps when idle and wakes on a request. |
| **Scheduled Fly Machine** | Wakes the Sprite every hour. |
| **Sprites connectors** | Carry the keys for GitHub, TypeSafe AI, Pinecone, Tigris and Exa, so none of them sits on the Sprite. |
| **Worker Sprites** | One drafts each fix with Claude Code, with its network limited to Anthropic. One runs your tests, with no secrets. One deploys with a pinned flyctl. Each is deleted after its run, so your repo's code never runs on the agent's Sprite. |
| **A second, public Sprite** | Serves the [read-only page](https://omnidelta-live-fbsi.sprites.app/) with no credentials on it. |
| **Jev** by TypeSafe AI | Makes every judgment, as a probability: is this source official, is the change breaking, is an advisory reachable, which code does a change touch. |
| **Pinecone** | Holds each app's code in pieces, embedded by Pinecone, one namespace per app, and finds the code a change is about by meaning. |
| **Tigris** | Keeps the snapshots of every source and the logs of every test run. |
| **Exa** | Finds a dependency's official sources when its registry names none. |
| **Claude Code** | Reads release notes into quoted changes, drafts fixes, and prepares apps for Fly.io, always headless and with no shell on your code. |
| **Fly.io** | Where your apps are deployed after a merge. |

<img src="docs/architecture.svg" alt="The agent on its Sprite, the services it reaches through Sprites connectors, the public sources it reads, and the worker Sprites that draft, test and deploy." width="840">

## See it running

- **[The read-only copy](https://omnidelta-live-fbsi.sprites.app/app)** of a real Omnidelta: Home, Updates with each update's details, Activity, the week and the docs. Its agent publishes these screens from its Sprite; nothing there can be changed.
- **The apps it looks after:** [recipe-box](https://github.com/njts/recipe-box) (Node), [standup-bot](https://github.com/njts/standup-bot) (Python), [linkwatch](https://github.com/njts/linkwatch) (Go) and [omnidelta-demo](https://github.com/njts/omnidelta-demo). Their pull requests labelled by Omnidelta are its work.

## Two switches per app

| | What Omnidelta does |
| :- | :- |
| **Watch** | Finds the updates that touch the app's code, each with the lines it touches, the source's own words, and how sure it is. You press Update and get a tested draft pull request. |
| **Auto-update** | Applies them, one at a time: drafts the change, runs your tests, merges when they pass, and deploys the app to Fly.io. Anything it is not sure about waits for you, with the reason. |

<img src="docs/screens/app.png" alt="An app's tile: Watch on, Auto-update off, and a Deploy to Fly.io button." width="360">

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

## Develop

```sh
make test   # Go tests, web tests, type checks and the production build
make run    # the app on :8080
```
