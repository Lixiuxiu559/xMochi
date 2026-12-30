# xMochi (墨尺)

[简体中文](README.md) | English | [Usage guide](docs/usage.en.md)

xMochi runs your project's existing code checks locally and helps you find problems introduced or fixed by this change.

## Installation

macOS / Linux:

```sh
curl -fsSL https://raw.githubusercontent.com/Lixiuxiu559/xMochi/main/install.sh | sh
```

Windows (PowerShell 5.1+):

```powershell
powershell -c "irm https://raw.githubusercontent.com/Lixiuxiu559/xMochi/main/install.ps1 | iex"
```

Go and manual directory creation are not required. If your terminal cannot find `xmochi`, follow the installer's PATH hint and run `xmochi version` in the current terminal to confirm. Installer sources: [install.sh](install.sh) / [install.ps1](install.ps1); see the [Usage guide](docs/usage.en.md) for review and installation instructions.

## Usage

In the project root, run `xmochi init` in an interactive terminal: before confirmation it only scans statically, runs no Git/check tools, and writes nothing; review the exact argv, tool identity, input scope, and write plan, then enter `y`/`yes` (default No) to write config plus protected trust/registry in one transaction; then run `xmochi check --full`. Go projects get a built-in Go format check (`gofmt -l`, Go files only; it does not replace tests or coverage). Custom projects can explicitly generate an editable config skeleton on the first `init`, fill in rules/scripts, re-run `init` to authorize, and run `check --full`.

From a configured project root authorized on this machine, you can also run `xmochi check` directly; with no incremental changes it runs no tools and prints a notice, so use `xmochi check --full` for the first full check. For first-time onboarding and authorization boundaries, see [Maintainer one-time setup](docs/usage.en.md#maintainer-one-time-setup); for a no-checkout demo, see [Example scripts](docs/usage.en.md#example-script-acquisition-on-main-not-in-the-v030-tag).

Optional SonarQube integration and same-repository multiple worktrees are supported; see the [Usage guide](docs/usage.en.md).

## Upgrading

Run `xmochi update`.

## Documentation and community

[Usage guide](docs/usage.en.md) · [Contributing](CONTRIBUTING.md) · [Code of Conduct](CODE_OF_CONDUCT.md) · [Security reporting](SECURITY.md) · [Changelog](CHANGELOG.md) · [Releases](https://github.com/Lixiuxiu559/xMochi/releases) · [MIT License](LICENSE)
