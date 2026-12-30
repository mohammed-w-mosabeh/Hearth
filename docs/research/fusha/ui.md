# UI research (F2)

2026-12-22. Eight web searches, read as data. Notes come from product pages, manuals, READMEs, papers and reviews, not from using the programs, except where marked "own knowledge": there the searches gave no page and the note is common knowledge about the tool, so nothing in the design rests on it alone.

| Product | Idea taken | Weakness avoided |
|---|---|---|
| DaisyDisk (rings) | Rings with the folder in the middle; click to go in | Small items merge into one grey slice that says little. Ours are a counted row in the list |
| Filelight (rings; own knowledge) | Depth fades with each ring | No list beside the rings |
| GNOME Disk Usage Analyzer (rings and boxes; own knowledge) | One tree, two drawings, decimal units | Shows sizes, not what can go |
| WizTree (boxes) | Sorted list next to the map | Colours stand for file types, so they say nothing about safety |
| WinDirStat (boxes) | Map and list stay in step | Thousands of tiny boxes without names |
| SpaceSniffer (boxes) | Plain labelled boxes, folder name on top | A window of its own with its own controls |
| GrandPerspective (boxes) | The whole tree at one glance | No names on the map at all |
| CleanMyMac Space Lens (bubbles) | One level at a time | Reviews call it slow; bubbles waste space |
| ClearDisk (risk bars) | Every item carries a risk word | Three words that do not say what happens after. Ours say how it comes back |
| CleanMyDev (badges) | Listed by tool | No public evidence for how its badges are decided |
| Mole (terminal) | Explore first, clean second | `purge` deletes at once. Ours holds first |
| ncdu (list) | The keyboard does everything | Deletes at once after one key |
| gdu (list) | Share of the parent beside each size | Same |
| Czkawka and Krokiet (tables) | Plain tables with tick boxes and paths | Selection rules sit in a menu; the user cannot see why a row is ticked |
| npkill (list) | Last use beside the size | One key deletes, no plan |
| Linear (lists) | The bar that acts on a selection adds it up and has a key | The bar only shows once something is ticked. Ours stays, since items start ticked |
| Raycast (palette) | One word gets you there: "Free up space" in Ctrl+K (F10) | Nothing to see without knowing the word |

## Rings or boxes

Stasko and others (2000, `ijhcs00.pdf` at Georgia Tech) compared both on file tasks: people did better with rings on several tasks and preferred them, since the hierarchy is explicit. A later small study (arXiv 1908.01277) had boxes last among the drawings it compared. Boxes still fit more names. So rings come first, boxes are one click away, and the list always shows.

## Direction: map and ledger

The spec's default stands. What the research changed:

1. The map is for looking, the ledger for choosing. Nothing is ticked on the map.
2. Colour on the map means the recovery label, never the file type. What stays is grey.
3. The list beside the map holds everything the drawing holds and takes the keyboard. The drawing is hidden from screen readers.
4. Each row says why it is there and how it comes back, before its path.
5. The bar at the bottom adds up what is ticked across all tabs.

Screens: `docs/design/fusha/`, taken by `test/e2e/design/fusha.mjs` on invented data.
