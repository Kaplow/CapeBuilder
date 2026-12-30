# Cape Builder

A hero planner for **City of Heroes: Homecoming**. Pick powers, slot enhancements, and see
what your build really does. Uses Homecoming's live game data from December 8, 2026.

## Download

**[Get the latest version](https://github.com/Kaplow/CapeBuilder/releases/latest)**

Unzip **CapeBuilder-(version)-Windows.zip** and double-click **Cape Builder.exe**. Nothing to install.
It needs Windows 10 or 11 with Microsoft Edge or Google Chrome.

Windows may say "Windows protected your PC" the first time, because Cape Builder isn't
code-signed. Click **More info > Run anyway**.

## What it does

- Every archetype, power pool, epic and patron set, with enhancements, sets and procs
- Incarnates, accolades, inspirations and temporary powers
- Totals for defense, resistance, damage, recharge, recovery and more
- Combat stats: an estimate of DPS, endurance use and survival against a group you choose
- A shopping list for everything in the build
- Opens Mids builds (.mbd and .mxd)

## Updates

Cape Builder checks for a new version each time it opens. When there is one, the button at the top
right turns yellow: click it and choose **Install version**. Cape Builder downloads it from this
page, checks it, and reopens with your build as you left it. See [what's new](CHANGELOG.md).

Builds are saved as `.cape` files in a **Cape Builder** folder in your Documents.

## Is it safe?

- It never touches the game.
- It works offline. It opens its window through Edge or Chrome, talking only to your own PC. The
  one exception is updates: each time it opens, it asks GitHub for the newest version number.
  Nothing is downloaded until you say so, and you can untick **Check when it starts** to stop it.
- All of the source code is on this page.

The DPS and survival numbers are estimates. If something looks wrong, open an issue with the
power's name and what you see in game.

## Build it yourself

Install [Go](https://go.dev/dl/), download the files on this page, and run in that folder:

    gzip -9nc app.html > app.html.gz
    GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-H windowsgui -s -w" -o "Cape Builder.exe" .

The version number is the `const VER=` line in `app.html`. Nothing else needs changing.

`app.html` is the whole planner: page, calculation engine, and the game data (gzipped JSON in the
`kdata`, `kico` and `kmxd` blocks). The `.go` files open it in a window and handle saving.

## Credits

- [Mids Reborn](https://github.com/LoadedCamel/MidsReborn) by LoadedCamel and its team (GPL-3.0).
  The calculations follow theirs.
- [Homecoming Build Companion](https://github.com/paragon-stats/homecoming-build-companion) (GPL-3.0),
  [HatesCoHPlanner](https://github.com/hateborne/HatesCoHPlanner) (GPL-3.0) and
  [CoH Sidekick](https://github.com/wednesdaywoe/coh-sidekick) (AGPL-3.0) for data and icons.

By the maker of [CapeStats](https://github.com/Kaplow/Capestats), a live combat stats window.

## License

Cape Builder is free software under the [GNU GPL 3.0](LICENSE), with no warranty.

It is an independent, fan-made tool, not affiliated with or endorsed by NCSOFT, NC Interactive,
Homecoming or Mids Reborn. City of Heroes is a registered trademark of NCSOFT Corporation. The
game's data, names and icons belong to their owners and are not covered by the license above.
