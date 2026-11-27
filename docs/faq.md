# Questions

## Does it run my code?

Not on its own Sprite. Your tests run on a worker Sprite that holds no credentials, can reach only package registries, and is deleted after the run. The worker that drafts a fix runs nothing from the repo.

## Can it merge without me?

Only for an app where you turned on Auto-update, and only after the tests pass on the change. Otherwise it opens draft pull requests and leaves them to you. See [Auto-update and deploys](auto-update.md).

## What does it need?

GitHub, through its Sprites connector, and one Claude credential. Everything else is optional and has a fallback: see [Install](../INSTALL.md). The Settings page and the setup checklist show what this install has.

## Which apps does it understand?

Node.js, Python and Go projects, their Dockerfiles and Compose files, their GitHub Actions workflows, and the platforms they deploy to. See [How it works](how-it-works.md#1-map-the-app) for the files it reads.

## Why does an update say "Not sure"?

Jev's top verdict was below 67%. The update waits for you with the number, and its details show the probability of each verdict. See [How sure it is](judgments.md).

## What does it send to Pinecone?

Pieces of your code of up to 24 lines, one namespace per app. Keys with a known shape, passwords in URLs and the values of settings named as secrets are blanked first, and private key blocks are left out. Tests, generated and minified files are not sent.

## What if Claude hits a usage limit?

The agent's page says which connection stops work, what it does not do meanwhile, and Claude's own words, such as when the limit resets. Reading starts again on the next check after it works.

## What does it cost to run?

Sprites bill by the second and cost nothing while they sleep. Claude uses your plan or your API key. The free Pinecone plan is enough for most apps.

## How do I remove it?

Run `sprite destroy omnidelta-main`, then delete the connectors in the Fly dashboard, and the waker's Fly app if you made one.
