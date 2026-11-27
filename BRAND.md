# Omnidelta brand

Omnidelta joins omni, every, and delta, change. It watches every change in everything your code depends on.

## Mark

The O and the Δ are cut like the characters of a split-flap departure board, and their halves are moved apart.

| Part | Measure |
| :- | :- |
| Shapes | A true circle and an equilateral triangle, both 64 units tall |
| Band | 8 units, one eighth of the height, measured at right angles to every edge |
| Spacing | 8 units between O and Δ at their closest point |
| Hinge | 4 units, at half height, through both shapes |
| Shift | Top halves 4 units right, bottom halves 4 units left |

The mark is drawn as filled paths only: no strokes and no font glyphs.

- **Colour:** always one colour. Use ink on paper, or paper on ink.
- **Clear space:** keep 16 units, two bands, empty on every side.
- **Size:**
  - Smallest size: 16 px tall.
  - In square places under 32 px, such as favicons and app icons, use the Δ alone (`favicon-*.svg`). It is drawn on a 16 px grid with a 2 px band, a 1 px hinge and halves moved 1 px each way.
- **Never:** recolour one half, add effects, change the shift, or set the mark in yellow on paper.

## Colour

| Role | Light | Contrast | Dark | Contrast |
| :- | :- | -: | :- | -: |
| Paper | `#F6F5F0` | | `#121210` | |
| Ink | `#141413` | 16.9:1 | `#F0EFE9` | 16.3:1 |
| Grey 1, secondary text | `#5F5E58` | 6.0:1 | `#A3A198` | 7.2:1 |
| Grey 2, hairlines | `#D9D7CE` | | `#33322D` | |
| Accent, signal yellow | `#FFD31A` | | `#FFD31A` | |
| Text on the accent | `#141413` | 12.8:1 | `#121210` | 13.0:1 |
| Well, a board column's ground | `#ECEAE3` | | `#0B0B0A` | |
| Card, on the well | `#FBFAF7` | | `#1C1C19` | |
| Frame: the top bar and split flaps | `#141413` | | `#000000` | |
| Text on the frame | `#F6F5F0` | 16.9:1 | `#F0EFE9` | 18.4:1 |
| Quiet text on the frame | `#A3A198` | 7.2:1 | `#A3A198` | 8.6:1 |
| A panel or flap on the frame | `#23231F` | | `#161614` | |
| Done, needs you, failed: on the frame | `#7BD49A` `#FF9F5A` `#FF8A80` | 10.5, 9.3, 8.2:1 | the same | |
| Breaking | `#B3261E` | 6.0:1 | `#FF8A80` | 8.2:1 |
| Act by date | `#9A4600` | 5.9:1 | `#FF9F5A` | 9.3:1 |
| Worth implementing | `#1E6B3A` | 6.0:1 | `#7BD49A` | 10.5:1 |

Contrast is measured against paper, except for text on the accent.

- **Yellow is a ground under ink, like a highlighter.** It marks matched code, the drop target, the update that is open, the chosen row, and the count of what asks for you. It is never text on light paper.
- **On the frame, yellow is the departure board's letters:** the current page, the figure that asks for you, the way in on the front page, and a flap as it lands on a change.
- **Status colours** mark verdicts only, never decoration. A verdict is always named in words as well.
- **Text contrast:** all text meets WCAG AA (4.5:1).

## Type

| Family | Weights | Use |
| :- | :- | :- |
| IBM Plex Sans | 400, 600 | Text and headings |
| IBM Plex Mono | 400 | Code, file paths, evidence and figures |

Both families use the SIL Open Font License 1.1 (`assets/fonts/LICENSE.txt`) and are served by the app. Hierarchy comes from size and weight only.

| Token | Size / line | Use |
| :- | :- | :- |
| `--text-3xl` | 48 / 56 | Display |
| `--text-2xl` | 32 / 40 | Page title |
| `--text-xl` | 24 / 32 | Section |
| `--text-lg` | 20 / 28 | Lead text |
| `--text-base` | 16 / 24 | Body, card titles |
| `--text-sm` | 14 / 20 | Board text, tables |
| `--text-xs` | 12 / 16 | Card details, labels |

## Layout

- **Spacing:** an 8 px spacing scale of 8, 16, 24, 32, 48 and 64. Line heights sit on a 4 px baseline.
- **Lines and corners:** hairline borders. Controls have 4 px corners and surfaces 6 px; split flaps, the frame's bands and the status bar along a card stay square, as the board they come from is. Focus rings are 2 px with a 2 px offset.
- **Depth:** one soft shadow, for what floats above the page: dialogs, the update sheet, menus, toasts, and the views of the app on the front page. Cards resting on the page have a hairline.
- **Motion:** 120 to 200 ms, easing out, for state that changes and layers that arrive. Nothing moves on load except the front page's flaps, and they hold still for people who ask for less motion.
- **Icons:** line icons at the size of the text, beside the words they stand for, never instead of them.
- **Text:** left-aligned.
- **Not used:** gradients, glows, glass effects, emoji or sparkles as icons, stock illustrations, pill shapes, purple-to-blue palettes, centred marketing sections inside the app, and shadows under resting cards.

## Voice

Plain and exact. Say what changed, where, and by when. Lead with the work done. Show confidence as a number.

| Write | Not |
| :- | :- |
| lodash 4.17.20 has a command injection advisory in `_.template` (GHSA-35jh-r3h4-6jhm). web/src/receipt.js:6 calls it. Fixed in 4.17.21. | Critical security risk detected! Upgrade now to keep your app safe. |
| Python 3.8 reached end of life on 7 Oct 2024. api/.python-version:1 and api/Dockerfile:1 pin it. | Heads up! Your Python version might be getting a little old. |

- **Numbers:** dates as 7 Oct 2024, figures as numerals, percentages without decimals.
- **Evidence:** name the file and line for every claim about the code.
- **Tone:** no selling adjectives, no emoji, no exclamation marks.

## Files

`assets/` holds every format in light, dark and single colour:

- `mark-*.svg`: the mark.
- `wordmark-*.svg`: the mark with the name. The O is as tall as the capitals, with two bands between mark and name.
- `favicon-*.svg`: the Δ alone, for 16 px squares.
- `slack-avatar-*.svg` and `.png`: 512 × 512.
- `social-*.svg` and `.png`: 1200 × 630.
- `tokens.css`: every colour, size and font the interface may use.
- `fonts/`: IBM Plex Sans and Mono, Latin-1 subsets, with their licence.
