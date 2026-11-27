# How it works

One change, from a project's release note to a merged pull request. The example is from the demo app: openai 1.0.0 changed what its responses are.

## 1. Map the app

When you turn on Watch, Omnidelta downloads the repo as an archive through the GitHub connector and reads it as text. It never runs it.

| It reads | For |
| :- | :- |
| `package.json`, `package-lock.json` | npm libraries |
| `requirements*.txt`, `pyproject.toml`, `poetry.lock`, `uv.lock` | Python libraries |
| `go.mod` | Go modules |
| Dockerfiles and Compose files | Container images |
| `.github/workflows/*.yml` | CI actions, runtimes and GitHub-hosted runners |
| `.nvmrc`, `.python-version`, `.tool-versions`, `runtime.txt` | Runtime versions |
| `fly.toml`, `vercel.json`, `netlify.toml`, `serverless.yml`, `app.yaml` | Where the app runs |

Each dependency keeps the file and line it came from, such as `api/requirements.txt:5` for `openai==0.28.1`.

## 2. Find each dependency's official sources

For each dependency, Omnidelta looks for the pages its makers publish changes on:

1. the package registry, which names the project's repo,
2. the repo's changelog files and releases, through the GitHub connector,
3. known official pages for runtimes, images and services,
4. a web search with Exa, only when nothing else turned up.

Jev decides whether each page is official. At 70% or more it is watched; at 30% or less it is left out; in between it waits as unsure until you mark it. Known vulnerabilities come from OSV, and end-of-life dates from endoflife.date, so they need no deciding.

## 3. Read what changed

Every hour by default, Omnidelta reads each source again and keeps a snapshot. Only the text that is new since the last one goes to Claude, which lists each change it makes and quotes the source for it. A change whose quote is not in the source is dropped.

> Response objects are now pydantic models and no longer conform to the dictionary shape. However you can easily convert them to a dictionary with `model.model_dump()`.

That is the quote behind the example, from the openai-python repo's discussion of 1.0.0.

## 4. Find the code it touches

- **By name:** a change that names a function, module, setting or version is searched for in the code, and each line that uses it is kept with its file and number.
- **By meaning:** a change that names nothing to search for is searched for in Pinecone. Each app's code is kept there in pieces of up to 24 lines. The 3 closest pieces go to Jev, which decides which one, if any, uses what changed. A piece counts only when Jev is at least 70% sure.

No line names the openai change above. Pinecone found `api/crumb/products.py:42`, which indexes a response as a dictionary, and Jev was more than 99% sure it uses what changed.

Before code is sent to Pinecone, keys with a known shape, passwords in URLs and the values of settings named as secrets are blanked. Tests, generated and minified files stay out.

## 5. Decide what it means

Jev answers one question for each change it found in the code: is it breaking, does it have a date to act by, is it worth doing, or can it be ignored? It gives a probability for each answer. Below 67% for the top one, the update waits for you. See [How sure it is](judgments.md).

For known vulnerabilities, Jev decides for each advisory whether the code reaches it, from the lines that use what the advisory names.

## 6. Draft the fix

When you press Update, or Auto-update picks the update, Omnidelta creates a worker Sprite and runs Claude Code on a copy of the repo. Claude Code can read and edit files and nothing more: it has no shell, and its Sprite can reach Anthropic only. It returns a patch, and the worker is deleted.

## 7. Test it

A second worker Sprite installs the app and runs its CI tests twice: before the change, and after it. It holds no credentials and can reach only the package registries. The pull request says how each test job went, such as "The web tests passed before the change and passed after it."

## 8. Open the pull request

Omnidelta opens a draft pull request on your repo with the change, its sources, the lines it touches and the test results. It comes from Omnidelta's own GitHub App when you set one up, and from you otherwise.

## 9. Merge and deploy

With Auto-update on, a pull request whose tests passed after the change is merged, and the app is deployed to Fly.io. Anything else waits for you. See [Auto-update and deploys](auto-update.md).
