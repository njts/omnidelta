# Auto-update and deploys

Each app has two switches on the Apps page.

| Switch | What Omnidelta does |
| :- | :- |
| **Watch** | Lists the updates that touch the app's code. You press Update and get a tested draft pull request. |
| **Auto-update** | Applies them on its own, one at a time: drafts the change, runs the tests, merges when they pass, and deploys the app to Fly.io. |

## What Auto-update merges

An update is merged only when all of these hold:

- Auto-update is on for the app, and the agent is not paused. Both are read again just before the merge.
- Jev was sure of its verdict, and its kind is one you chose in Settings: security fixes, end of life, deprecations, API changes, new features or pricing changes.
- The tests ran after the change and passed. Omnidelta merges the exact commit they passed on.
- GitHub agrees: no branch protection, required review or conflict stands in the way.

## What it leaves for you

The pull request stays open, as a draft for your review, when:

- the tests failed after the change, timed out, or no tests cover it,
- the change edits what decides how it is tested: CI workflows, the scripts and Makefile targets CI runs, or npm scripts,
- the upgrade also brings changes Auto-update leaves to you, such as one Jev was not sure of,
- GitHub would not merge it.

After an update fails, the app waits an hour before the next one, as whatever broke one update is likely to break the next. Settings changes the wait.

## Deploys

After a merge, Omnidelta deploys the app when:

- a Fly.io deploy token is in Settings, from `fly tokens create org`,
- the repo is linked to a Fly.io app in your organization: the one its `fly.toml` names, one with the same name, or the one you choose on the app's page,
- deploying after a merge is on in Settings (it is by default).

A deploy runs on its own worker Sprite. It runs only `flyctl`, a pinned release checked against its published checksum, gets the token over stdin for one command, builds on Fly.io's remote builders, and is deleted afterwards. Your repo's code is never run on it.

## Not on Fly.io yet

An app with no Fly.io app has **Deploy to Fly.io**. Claude Code prepares it on a worker Sprite (a Dockerfile and a `fly.toml`), the tests run, a pull request records the change, and Omnidelta creates the Fly.io app and deploys it. It never creates a Fly.io app any other way.

## Pausing

Turning the agent off in Settings stops everything it starts on its own: it reads no source and applies no update. Updates you start still run.
