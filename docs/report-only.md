# Someone else's repo

On the Apps page, **Add someone else's repo** takes any public GitHub repo. Omnidelta reads it and decides what each change means, as for one of your own, in report-only mode.

## What it does

- Maps its dependencies, finds their official sources and reads them.
- Finds the lines each change touches, and checks each known vulnerability against the code.
- Writes a one-page report on the repo's **Report** tab, which you can print.

## What it never does

- Open a pull request, file an issue, comment, or post anything to the repo.
- Draft a fix, run its tests, merge or deploy.
- Show its findings anywhere public. The report stays behind your Sprite's private URL.

## The report

| Section | What is in it |
| :- | :- |
| Act now | Breaking changes and dated ones that Jev was sure of |
| Known vulnerabilities | Each library's advisories, sorted by what the code reaches |
| Waiting for your call | Changes Jev was not sure of |
| Worth doing | Changes that help the code without breaking it |
| Dependencies | Everything it depends on, and where each one's changes are read |

Every line of code in it is at the commit it read, and every quote is from the dependency's own source or a vulnerability database.
