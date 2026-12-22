<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/logo-dark.svg">
    <img src="assets/logo.svg" alt="lazymanager" height="120">
  </picture>
</h1>

A TUI package manager inspired by lazygit and lazydocker. It brings together system package managers (Linux, *BSD, and Homebrew on macOS) and, when running inside a project, the project's package managers as well.

## Installation

On Linux, macOS or FreeBSD (amd64/arm64), install the latest release into `~/.local/bin`:

```sh
curl -fsSL https://raw.githubusercontent.com/shenri1/lazymanager/main/install.sh | sh
```

To choose the version or the directory, set the variables on the `sh` side of the pipe: `... | VERSION=0.2.5 BIN_DIR="$HOME/bin" sh`.

Or download a binary (Linux, macOS, FreeBSD; amd64/arm64) or a `.deb`/`.rpm`/`.apk` package from the [Releases page](https://github.com/shenri1/lazymanager/releases). No Go required.

Or, with Go:

```sh
go install github.com/shenri1/lazymanager@latest
```

Or, build from source:

```sh
go build -o lazymanager .
```

## Usage

```sh
lazymanager            # Inspects the current directory
lazymanager -C ~/proj  # Inspects another directory
lazymanager --system   # Starts on the System tab
lazymanager --project  # Starts on the Project tab
lazymanager --no-project  # Only system managers
lazymanager --theme ayu-light  # Overrides the configured theme
lazymanager --list-themes
lazymanager --print-config     # Prints the default config.toml
lazymanager --validate         # Checks config.toml and shows the lines with errors
lazymanager --version
```

## Managers Tabs

The **Managers** panel has two tabs, **System** and **Project**, each with its own cursor. The Project tab appears when at least one project manager is detected and is selected automatically when you are inside a project: in a git repository with manifests, or with a manifest in the current directory or above it. Otherwise lazymanager starts on the System tab, and the status bar says when it found projects in subfolders. The home directory is never treated as a project, even as a dotfiles repository. In the home and system directories the scan waits until you open the Project tab, and it skips the hidden folders of the home and the Go module cache. `[` and `]` switch tabs from any panel and move the focus to Managers; clicking a tab name does the same. The `managers.start_tab` config option (`auto`, `system` or `project`) and the `--system`/`--project` flags force the initial tab.

Project detection scans the whole repository in the background (a spinner appears on the tab title). Git repositories are listed with `git ls-files --cached --others --exclude-standard`, so `.gitignore` is respected; outside git a filesystem walk uses a fixed ignore list (`node_modules`, `target`, `.venv`, `vendor` and similar). Depth, file count and time are capped so large monorepos cannot stall the UI. Each pair of manager and directory is one item, for example `npm  web/`, and its commands run in that directory. Managers whose binary is not installed stay visible, dimmed and marked `not installed`, without actions. Source files without a manifest may produce a non-actionable notice such as `python: no manifest (requirements.txt/pyproject.toml) found in tools/`.

Project commands are only run after the directory is trusted. Selecting an untrusted project asks for confirmation; the decision is stored in `~/.config/lazymanager/trusted.json`. Commands are loaded on demand for the selected item, never for every subproject at once.

## Keybindings

| Key | Action |
| --- | --- |
| `tab` / `shift+tab` | Switches the focused panel |
| `1` `2` `3` `4` / `h` `l` / `←` `→` | Focuses Managers / Packages / Updates / Details |
| `[` / `]` | Switches the Managers tab (System / Project) |
| `j` `k` / `↑` `↓` | Moves the selection |
| `pgup` / `pgdown` | Moves one page in lists / scrolls Details |
| `g` / `G` | Jumps to the beginning / end |
| mouse | Click to focus, select or switch tabs; scroll wheel moves the list or scrolls Details |
| `/` | Filters the focused panel, Packages or Updates (case-insensitive; each keeps its own filter; `esc` clears the focused one) |
| `s` | Searches the selected manager's registry (or its CLI) |
| `S` | Searches any supported registry, even outside a project |
| `i` | Installs one or more packages (space-separated, e.g. `htop btop`) or the selected search result |
| `space` | Marks or unmarks the package in Packages or Updates |
| `v` | Starts or ends a range of marks |
| `ctrl+a` | Marks or unmarks all visible packages |
| `d` | Removes the selected or marked packages with one command (confirmation required) |
| `u` | Upgrades the selected or marked packages with one command (confirmation required; `apt` and `dnf` simulate marked packages first) |
| `U` | Upgrades all packages (confirmation required; `apt` and `dnf` show a simulation first) |
| `A` | Upgrades everything: all system managers with pending updates |
| `c` | Cleans orphan packages and cache of `apt`, `dnf`, `pacman` or `brew` (preview and confirmation) |
| `z` | Undoes the last project operation (confirmation required) |
| `r` | Reloads packages and updates for the current manager |
| `enter` | Loads package or update details |
| `o` | Opens the web page of the package selected in Packages or Updates |
| `@` / `5` | Shows the commands run in this session |
| `?` | Shows help |
| `q` / `ctrl+c` | Exits |

Commands that modify the system run inside the TUI, with live output displayed in the **Details** panel. When `sudo` requires a password, a masked input modal prompts for it. The password is sent only to `sudo -S -v` through stdin (never as a command-line argument). Subsequent commands run with `sudo -n`.

This relies on the sudo credential cache (`timestamp_timeout` greater than zero, which is the default).

Every command that lazymanager runs to change something is also appended to `~/.local/state/lazymanager/history.log` (or under `$XDG_STATE_HOME`), readable only by you.

## Configuration

The file is `config.toml` in `$XDG_CONFIG_HOME/lazymanager` when `XDG_CONFIG_HOME` is set, otherwise in the user config directory (`~/.config/lazymanager` on Linux). It is optional, and an invalid value falls back to its default with a warning in the status bar. After editing it, run `lazymanager --validate`.

```sh
lazymanager --print-config  # Every option with its default and a comment
```

- `[theme]`: `ayu-dark` (default), `ayu-mirage`, `ayu-light`, `terminal` or a user theme. `[theme.colors]` overrides single colors.
- `[gui]`: Nerd Font glyphs and selection style.
- `[keybinding]`: one key or a list per action.
- `[managers]`: hidden managers, the pending-update warning threshold and the initial tab.
- `[security]`: see [Security Checks](#security-checks).

### Custom commands

Bind your own commands to a key in one panel. They are listed in the help (`?`).

```toml
[[custom_commands]]
key = "ctrl+o"
context = "packages"          # managers | packages | updates
managers = ["npm", "pnpm"]    # empty = all
description = "Open on npmjs.com"
command = ["xdg-open", "https://www.npmjs.com/package/{{.Package}}"]
confirm = false
output = "none"               # details (default) | none
```

| Variable | Value | Contexts |
| --- | --- | --- |
| `{{.Manager}}` | Manager name | all |
| `{{.Dir}}` | Project directory, or the inspected one for system managers | all |
| `{{.Package}}` | Selected package | `packages`, `updates` |
| `{{.Version}}` | Installed version | `packages`, `updates` |
| `{{.NewVersion}}` | Version available | `updates` |

`command` is a list of arguments run without a shell, and each variable stays inside one argument. For pipes or `&&`, set `shell = true`: the items are joined and run with `sh -c`, after a confirmation. The values then reach the shell as environment variables, so do not put a variable inside single quotes.

lazymanager never adds `sudo`; write it in `command` if you need it. With `output = "none"` the lists are not reloaded, so press `r` if the command changed them. Commands are read only from your `config.toml`, never from the inspected repository, and a project must be trusted before one runs in it.

User themes are TOML files in the `themes` subdirectory. `extends` starts from another theme, and `[colors]` accepts `#RRGGBB`, ANSI indexes `0`-`15` or an empty string to keep the terminal color.

## Package Pages

`o` opens the page of the selected package: the registry page for language managers (npm, PyPI, crates.io, pkg.go.dev, Packagist, RubyGems), or the homepage in the package metadata for `apt`, `dnf`, `zypper`, `pacman`, `makepkg` and `brew`. `apk`, `xbps`, `pkg` and `flatpak` have no page. Only `http` and `https` addresses are opened.

It uses `xdg-open` on Linux and FreeBSD and `open` on macOS. Over SSH or without a graphical session, the address is shown in Details and sent to the clipboard of terminals that support OSC 52.

## Upgrades

For `npm`, `pnpm`, `yarn` and `bun`, upgrading a pending update installs the latest version listed, even outside the range in `package.json`, and rewrites that range. The command is shown before it runs.

## Search

Language package searches use the registries directly: npm (also pnpm, yarn and bun), crates.io (cargo), Packagist (composer), RubyGems (bundle) and PyPI (pip, uv and poetry; exact-name lookup). Go has no registry search because pkg.go.dev exposes no stable public API; in the global search it accepts a module path for `go install <module>@latest`.

The search screen filters while you type (from two characters, after a 250 ms debounce), cancels obsolete requests, times out after 10 seconds and caches results for the session. `tab` switches between the query and the result list; in the list, `j`/`k` move, `space` marks results, `←`/`→` change registry, `enter` shows details and `i` installs all marked results (or the selected one). Installed packages are marked with `✓`. Every install is confirmed with its exact command. If a registry is unavailable, the manager's CLI search is used as a fallback.

`S` opens the search from any directory. Installs from `S` are global (`npm install -g`, `cargo install`, `go install`, `uv tool install` or `pipx install`, `gem install`, `composer global require`) and never use sudo. A registry install is also global when no matching project manager exists. If the required binary is missing, the search screen says so instead of running anything.

## Updates Panel

The four panels are arranged as follows: **Managers**, **Packages**, and **Updates** in the left column, and **Details** in the right column.

Updates are loaded in the background whenever you switch managers and cached per manager and directory, making it instantaneous to return to a previously visited manager.

The panel title displays `Updates (N) — <manager> (<dir>)`, so the target project is always visible; Packages uses the same context. When a manager does not support listing updates, the panel displays `updates not supported for <name>`. When there are no pending updates, a small green "all good" indicator is shown.

Starting at 30 pending updates (`managers.many_updates_threshold`), the title displays a yellow `⚠` warning, and the status bar shows an alert such as:

```text
dnf: 120 updates pending — press U to upgrade all
```

In the Updates panel:
- `enter` displays package information in Details.
- `u` upgrades the selected item.
- `U` upgrades all packages of the selected manager.

All upgrade operations require confirmation.

After any command that modifies the system, packages and updates are automatically reloaded.

The following managers support update listing: `apt`, `dnf`, `pacman`, `brew`, `flatpak`, `go`, `npm`, `pnpm`, `yarn` (Yarn 1 only), `bun`, `cargo` (needs `cargo install cargo-outdated`), `uv`, `poetry`, `pip`, `bundle`, and `composer`.

pip has no native "upgrade all": `U` upgrades the packages listed in the Updates panel.

Other managers remain available for all their supported operations but display a message indicating that update listing is unsupported.

## Caching

Package details load after the cursor rests for a moment and are kept in memory. Returning to a manager shows its last package list at once, marked `(cached)`, while it reloads in the background. `r` and any install, remove or upgrade discard these caches.

## Rollback

Before every install, remove or upgrade on a project manager, lazymanager saves a copy of that directory's manifest and lockfiles under the user cache directory (`~/.cache/lazymanager/rollback/<hash of the directory>/` on Linux). Only the last operation is kept per directory. The JSON metadata records the operation, its time and the SHA-256 of the files after the operation.

Press `z` to undo the last operation of the selected project manager. A confirmation shows the files that will be restored, any files created by the operation that will be removed, a warning when a manifest or lockfile changed since the operation, and the exact synchronization command: `npm ci`, `pnpm install --frozen-lockfile`, `yarn install --frozen-lockfile`, `bun install --frozen-lockfile`, `uv sync`, `poetry install`, `cargo fetch`, `go mod download`, `composer install` or `bundle install`. Undo respects the trust mechanism and never runs project commands for an untrusted directory.

`pip` has no lockfile, so its installed versions are saved with `pip freeze`. Undoing a pip operation restores the previous pinned versions and uninstalls packages added by the operation. After a successful pip install or upgrade, `pip check` runs automatically and any dependency conflict is shown in Details.

Rollback does not undo install scripts that already ran. If a malicious package ran code, rotate tokens and credentials separately.

System managers are out of scope.

## Cleanup

Press `c` to clean the selected system manager. lazymanager first runs a read-only preview and shows in Details what will be removed and the exact commands. Nothing runs until you confirm.

| Manager | Preview | Cleanup |
| --- | --- | --- |
| `apt` | `apt-get -s autoremove` | `apt-get autoremove`, `apt-get clean` |
| `dnf` | `dnf repoquery --unneeded` | `dnf autoremove`, `dnf clean packages` |
| `pacman` | `pacman -Qdtq`, `pacman -Rns --print` | `pacman -Rns`, `paccache -r` (needs `pacman-contrib`) |
| `brew` | `brew autoremove -n`, `brew cleanup -n` | `brew autoremove`, `brew cleanup` |

Cleaning the cache removes package files that could be used to downgrade.

## Security Checks

When `[security] enabled = true` (the default), lazymanager queries [OSV.dev](https://osv.dev) for every installed package and every dependency found in the project's lockfile. This includes indirect dependencies that the Packages panel does not list. Supported lockfiles are `package-lock.json`/`npm-shrinkwrap.json`, `pnpm-lock.yaml`, `yarn.lock`, `bun.lock`, `poetry.lock`, `uv.lock`, `Cargo.lock`, `composer.lock`, `Gemfile.lock`, `go.sum` and `go.mod`.

**Privacy:** package names, versions and the matching ecosystem are sent to OSV.dev, a service maintained by Google. No user or machine identifiers are sent, and the User-Agent is the generic `lazymanager`. Results are cached on disk for one hour under the user cache directory (`~/.cache/lazymanager/security.json` on Linux). Without network access the panel keeps working and shows `security check unavailable`. When `min_release_age_days` is set, release dates are also queried from the package registries (npm, PyPI, crates.io, Go, Packagist and RubyGems).

Advisory text is sanitized before display. Malicious packages (`MAL-…` advisories) are marked `!!` in red; critical/high vulnerabilities get a red `!` and medium/low ones a yellow `!`. Affected packages that have no update available are also marked in the Packages panel, and the Managers panel shows a red `N!` badge. `u` proposes the fixed version from the advisory, or removal when a malicious version has no fix.

To opt out (or to mark updates published less than N days ago with `⏳` and sort them last):

```toml
[security]
enabled = false
min_release_age_days = 3
```

## Supported Package Managers

**System:** `apt`, `dnf`, `pacman`, `zypper`, `apk`, `xbps`, `pkg` (FreeBSD), `brew`, `flatpak`.

**Project:** `go` (`go.mod`), `makepkg` (`PKGBUILD`), `npm` (`package.json`), `pnpm` (`pnpm-lock.yaml`), `yarn` (`yarn.lock`), `bun` (`bun.lockb` / `bun.lock`), `cargo` (`Cargo.toml`), `uv` (`uv.lock`), `poetry` (`poetry.lock`), `pip` (`requirements.txt` / `pyproject.toml` / `setup.py`, without `uv.lock` or `poetry.lock`), `bundle` (`Gemfile`), `composer` (`composer.json`).

Only package managers whose binaries are available in `PATH` have actions. Project-level managers require their detection files in the inspected directory, one of its parents (up to the git repository root or `$HOME`) or any subdirectory of the repository; managers found without their binary are shown as `not installed`. Their commands run in the directory where the file was found.

`makepkg` is detected by `PKGBUILD` and requires both `makepkg` and `pacman`. Dependencies come from `.SRCINFO`; `makepkg --printsrcinfo` is used only for trusted projects. `i` installs missing dependencies and `u` builds and installs the package with `makepkg -si` (which calls `sudo` itself, so `makepkg` is never run through `sudo`).

pip uses the project's `.venv` when present; otherwise the system `python3` (or `python`).

When a `pnpm`, `yarn`, or `bun` lockfile is detected, `npm` is not offered.

## Project Structure

| Path | Content |
| --- | --- |
| `main.go` | Flags, configuration loading and program start |
| `internal/ui` | The Bubble Tea model: state, update loop, views and command execution |
| `internal/manager` | Supported managers (`table.go`), detection, output parsing, registry search, cleanup and rollback |
| `internal/security` | OSV.dev queries, lockfile reading and release dates |
| `internal/config` | `config.toml` |
| `internal/theme` | Built-in and user themes |
| `internal/history` | The command history file |

## Contributing

You need the Go version in `go.mod` or newer. CI runs these checks on every pull request:

```sh
test -z "$(gofmt -l .)"
go vet ./...
go test -race ./...
golangci-lint run
```

A package manager is one entry in `internal/manager/table.go`. Add code elsewhere only when its output or behavior does not fit the existing fields, and test parsers against sample output.

Comment what the code cannot say: why it does something, a constraint of an external tool or a safety rule. Do not restate names or signatures.
