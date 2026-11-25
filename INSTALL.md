# Installing Omnidelta

These steps install Omnidelta on a Sprite of your own. They are written so that a coding agent can follow them; the two steps that need a person say so.

Omnidelta runs as a service on one Sprite, behind the Sprite's private URL. It reaches GitHub and the other services through Sprites connectors, which keep their credentials out of the Sprite.

## What you need

- The `sprite` CLI, signed in: `sprite login`.
- One Claude credential, not both:
  - a subscription token, from `claude setup-token` (a Pro, Max, Team or Enterprise plan), or
  - a Console API key.
- A GitHub account, for the GitHub connector.
- Optional: a Sprites token, in the form `org-slug/org-id/token-id/token-value`. With it, Omnidelta creates the worker Sprites that draft fixes and run tests. Without it, changes are found and judged, but no fix is drafted.

## 1. Install

```sh
export CLAUDE_CODE_OAUTH_TOKEN=...   # or ANTHROPIC_API_KEY=..., never both
export SPRITES_TOKEN=...             # optional
curl -fsSL https://raw.githubusercontent.com/njts/omnidelta/main/install.sh | bash
```

The script creates the Sprite `omnidelta-main` if it does not exist, downloads the latest release onto it, stores the credentials in `/home/sprite/omnidelta/secrets` (mode 700, each file 600), and starts the `omnidelta` service on the Sprite's HTTP port. It installs nothing on your own machine. Without the variables, it asks for the credentials when it has a terminal.

It ends with:

```
Omnidelta is running on omnidelta-main at https://omnidelta-main-<id>.sprites.app
```

Other settings, all optional:

| Variable | Meaning |
| :- | :- |
| `OMNIDELTA_SPRITE` | The Sprite's name. Default `omnidelta-main`. |
| `OMNIDELTA_VERSION` | A release tag such as `v0.1.0`. Default: the latest release. |
| `OMNIDELTA_BINARY` | A `linux/amd64` binary on your machine to install instead of downloading one. |
| `OMNIDELTA_WAKER=1` | Also create the hourly waker (step 6). |

## 2. Add the connectors (a person does this)

In the Fly dashboard, open your organization, then Sprites, then Connectors, and add each connector below. Give every one the access policy **name prefix** set to the Sprite's name (`omnidelta-main` unless you changed it).

| Connector | Needed | Omnidelta uses it to | Without it |
| :- | :- | :- | :- |
| GitHub | Required | Read your repos and open draft pull requests on the ones you own | Nothing works |
| TypeSafeAI | Recommended | Judge sources, verdicts and reachability with Jev, with a probability for each | Claude answers the same questions |
| Tigris | Optional | Keep page snapshots and test logs | They are kept on the Sprite's disk |
| Exa | Optional | Search the web for official sources the registries do not name | Sources come from registries, repos and known pages only |

Connectors work only from inside a Sprite whose name starts with the prefix. Worker Sprites are named `od-fix-*` and `od-test-*`, so they never get connector access.

## 3. Check

```sh
sprite exec --no-stdin -s omnidelta-main -- /home/sprite/omnidelta/bin/omnidelta doctor
```

Each line is `ok`, `missing` or `failing`, with what the check found. Every required line must be `ok`. The same checks are on the Settings page under Connections.

The URL is private: open it in a browser signed in to your Sprites organization, or call it with `Authorization: Bearer <Sprites token>`.

## 4. Watch a repo

Open the URL, go to Repos and choose Watch a repo, then enter `owner/repo`. Omnidelta reads the repo's files and lists what it depends on. Check the list on the Stack tab and confirm it. Omnidelta then finds each dependency's official sources, reads what changed, and puts the changes that touch your code on the Board, each with the lines it touches and the source's own words.

A repo you do not own is watched in report-only mode: it is read and judged, and nothing is ever written to it. Its Report tab gives a one-page report.

## 5. Optional: pull requests from Omnidelta's own GitHub App (a person confirms)

Without an app, draft pull requests are opened as you, through the GitHub connector. To have them opened by Omnidelta's own bot, go to Settings, then Pull requests, and choose Create the Omnidelta app on GitHub. GitHub asks you to confirm the app and the repos it may write to. Its private key is stored in the Sprite's secrets folder.

## 6. Optional: the hourly waker

A paused Sprite runs nothing until a request reaches its URL. The waker is a scheduled Fly Machine that calls Omnidelta once an hour, so sources are read while nobody has the board open. With the `fly` CLI signed in, run the install with `OMNIDELTA_WAKER=1` and `SPRITES_TOKEN` set. It creates a small Fly app with one scheduled Machine, which holds the Sprite's URL and the token as Fly secrets.

## Updating

Run the install again. The credentials already on the Sprite are kept, and the service restarts on the new version. A fix being drafted when it restarts is marked failed; try it again from its card.

## Where things are

| Path on the Sprite | What |
| :- | :- |
| `/home/sprite/omnidelta/bin/omnidelta` | The binary |
| `/home/sprite/omnidelta/data/` | The SQLite database and repo snapshots |
| `/home/sprite/omnidelta/secrets/` | `claude_token` or `anthropic_api_key`, `sprites_token`, and the GitHub App's `github_app.pem` and `github_app.json` |
| `/.sprite/logs/services/omnidelta.log` | The service log |

## What Omnidelta will and will not do

- It never merges. It opens draft pull requests only on repos you own, and checks that through GitHub before every write.
- It never runs code from a watched repo on its own Sprite: repos arrive as archives and are read as text.
- Tests run on a separate worker Sprite that holds no credentials, can reach only the package registries and GitHub's release downloads (where Python versions come from), and is deleted after the run.
- The fix worker gets only the Claude credential, with one command, and can reach only `api.anthropic.com`. It edits files and returns a patch; it runs nothing from the repo.
- Text from web pages, advisories and repos is treated as data. Every change it reports quotes its source, and a change whose quote is not in the source is dropped.

## Uninstalling

```sh
sprite destroy omnidelta-main
```

Then delete the connectors in the Fly dashboard, and the waker's Fly app if you created one (`fly apps destroy <name>`).
