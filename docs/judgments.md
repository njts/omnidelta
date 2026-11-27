# How sure it is

Every judgment in Omnidelta is made by Jev, by TypeSafe AI, and comes with a probability. Jev answers with numbers, never with text, so what an update says about your code is built from the evidence: the source's own words, the lines it touches, and the probability.

## The four verdicts

| Verdict | Means |
| :- | :- |
| **Breaking** | The change breaks code this app has. |
| **Act by date** | Something stops on a date: an end of life, a deprecation, a price change. |
| **Worth doing** | The code works either way, but the change helps it: a fix, a security update, a feature it can use. |
| **Ignore** | The change does not affect this code. |

Jev gives a probability for each of the four. The update shows the most likely one. Its details show all four, and which Jev model gave them.

| Verdict | openai 1.0.0 on the demo app |
| :- | -: |
| Breaking | 71% |
| Act by date | 1% |
| Worth doing | 12% |
| Ignore | 16% |

## What waits for you

| Question | Jev must be at least | Below that |
| :- | -: | :- |
| What the change means for the code | 67% | The update waits for you, as **Not sure**, with the number |
| Whether a page is an official source | 70% | Between 30% and 70% it waits as unsure; below 30% it is left out |
| Whether the code reaches an advisory | 67% | The advisory shows as unclear |
| Which piece of code, found by meaning, uses a change | 70% | The change counts as not found in the code |

Settings changes every number here except the one for advisories. Every answer is kept with the model that gave it, such as `jev-1.14.0`.

## A probability is not a promise

A probability says how sure Jev is, not that it is right. Omnidelta never shows one as 100% or 0%: it reads >99% or <1%. Updates it is not sure of are the ones that wait for you, so the ones it applies on its own are the ones it was sure of.

## Without Jev

When the TypeSafe AI connector is not there, Claude answers the same questions, with the same probabilities, and the agent's page says Claude stands in for Jev.
