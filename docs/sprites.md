# Sprites and connectors

Omnidelta is a personal agent: it lives on a Sprite of your own, a small computer in your Fly.io account that keeps its disk while it sleeps.

## The agent's Sprite

The Sprite `omnidelta-main` runs one service: the app you see, its API, its schedule, and a SQLite database. Its URL is private: only members of your Fly.io organization can open it.

It never runs code from your repos. Repos arrive as archives and are read as text.

## Worker Sprites

Anything that runs code or changes a repo happens on a worker Sprite made for that one run and deleted after it.

| Worker | What it does | What it can reach | Credentials |
| :- | :- | :- | :- |
| `od-fix-*` | Claude Code drafts the change; it can read and edit files and nothing more | Anthropic only | The Claude credential, for one command |
| `od-test-*` | Installs the app and runs its tests, before the change and after it | Package registries and GitHub's release downloads | None |
| `od-deploy-*` | Runs a pinned, checksum-checked `flyctl` to deploy on Fly.io's remote builders; never your code | Any address, as Fly.io's builders are reached by IP | The Fly.io token, over stdin, for one command |

## Connectors

A Sprites connector holds a service's key in your Fly.io account and adds it to each request on the way out, so the key never reaches the Sprite. A connector serves only the Sprites its access policy names.

| Connector | Omnidelta uses it to | Without it |
| :- | :- | :- |
| GitHub (required) | Read your repos and open pull requests on the ones you own | Nothing works |
| TypeSafe AI | Make every judgment with Jev, with a probability | Claude answers the same questions |
| Pinecone | Search each app's code by meaning | Changes are found by the names and versions they give |
| Tigris | Keep page snapshots and test logs | They are kept on the Sprite's disk |
| Exa | Find official sources the registries do not name | Sources come from registries, repos and known pages |

Every connector's access policy is the name prefix `omnidelta-main`. Worker Sprites are named `od-…`, so they never get connector access.

## Credentials on the Sprite

Four credentials have no connector to carry them. Each is kept in a file in `/home/sprite/omnidelta/secrets` that only the service's user can read, and never in logs, arguments or environment files.

| Credential | Why |
| :- | :- |
| Claude subscription token, or a Console API key | Claude Code reads release notes and drafts fixes with it |
| Sprites token | To create and delete the worker Sprites |
| GitHub App key (optional) | So pull requests come from Omnidelta's own bot; each use makes a token for one repo, kept in memory |
| Fly.io deploy token (optional) | To deploy your apps |

## The public page

Optional. In Settings, under Public page, choose some of your own apps, and a Sprite of their own, `omnidelta-live` by default, serves a read-only page of the agent at work on them.

- That Sprite holds no credentials. Its name must not start with `omnidelta-main`, so it never gets connector access.
- The agent writes the page's data to it every two minutes while it works. The page shows only the apps you chose, never someone else's repo, and leaves out the words of failures and every connection's details.
- It starts private to your Fly.io organization, until you make it public in Settings.

## Waking up

A Sprite at rest runs nothing until a request reaches its URL. The optional waker, a small scheduled Fly Machine, calls Omnidelta once an hour, and Omnidelta decides what is due: reading sources, checking pull requests, applying updates. Opening the app wakes it too. While it works, it keeps its Sprite awake, and lets it sleep again when it is done.
