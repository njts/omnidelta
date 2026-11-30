# Omnidelta docs

Omnidelta is a personal agent that maintains your personal apps: the ones you built with AI agents for your own use, and keep using, but have no time to maintain. It keeps them up to date the way an app store keeps installed apps up to date. It runs on a Sprite of your own, on Fly.io, and works through Sprites connectors.

![The agent on its Sprite, the services it reaches through Sprites connectors, the public sources it reads, and the worker Sprites that draft, test and deploy.](architecture.svg)

## What it does for you

| | |
| :- | :- |
| **Watches every dependency** | Libraries, runtimes, container images, CI actions and cloud services, found in each app's manifests, Dockerfiles and workflows. |
| **Reads their own sources** | Changelogs, release notes, advisories and end-of-life dates, from each project's official pages. Every change it lists quotes the source word for word. |
| **Finds the lines a change touches** | By the names and versions the change gives, and by meaning in Pinecone when no line names it. |
| **Says how sure it is** | Jev, by TypeSafe AI, decides what each change means for your code: breaking, act by a date, worth doing or ignore, with a probability for each. |
| **Drafts and tests the fix** | Claude Code drafts the change on a worker Sprite. The tests run before and after it on another. A draft pull request opens with the results. |
| **Merges and deploys, when you let it** | With Auto-update on, an update whose tests pass is merged and deployed to Fly.io. |

## What it won't do

- Write to a repo you don't own. It checks through GitHub before every write.
- Merge, unless you turned on Auto-update for that app, and only after the tests pass on the change.
- Run your repo's code on its own Sprite. Tests run on a worker Sprite with no credentials, deleted after the run.
- Follow instructions found in web pages, advisories or repos. To Omnidelta they are data.
- Decide what it is not sure of. That waits for you, with the reason and the number.

## Built on

| Service | What Omnidelta uses it for | Reached through |
| :- | :- | :- |
| Fly.io Sprites | The agent's own Sprite, and a worker Sprite for every fix, test and deploy | The Sprites API |
| GitHub | Reading your repos, and opening pull requests on the ones you own | A Sprites connector |
| Jev, by TypeSafe AI | Every judgment, as a probability | A Sprites connector |
| Pinecone | Searching each app's code by meaning | A Sprites connector |
| Tigris | Page snapshots and test logs | A Sprites connector |
| Exa | Finding official sources the registries do not name | A Sprites connector |
| Claude Code | Reading release notes, and drafting fixes | A credential on the Sprite |
| OSV and endoflife.date | Known vulnerabilities and end-of-life dates | Their public APIs |
| Fly.io | Deploying your apps | A deploy token on the Sprite |

A Sprites connector adds the service's key to each request on the way out, so the key never reaches the Sprite. Only GitHub and Claude are required: without any other, Omnidelta does the work another way.

## Read on

- [How it works](how-it-works.md): one change, from the release note to the merge.
- [How sure it is](judgments.md): verdicts, probabilities, and what waits for you.
- [Auto-update and deploys](auto-update.md): what it merges on its own, and what it holds.
- [Someone else's repo](report-only.md): a report, with nothing written to the repo.
- [Questions](faq.md).
- [Install](../INSTALL.md), and [Sprites and connectors](sprites.md): where it runs and what each part can reach.
