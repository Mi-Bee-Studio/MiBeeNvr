# Homebrew Install (macOS / Linux)

> Applies to MiBeeNvr v0.16.3+ — tap: [Mi-Bee-Studio/homebrew-tap](https://github.com/Mi-Bee-Studio/homebrew-tap)

Homebrew covers the macOS and Linux install paths. On macOS you can pick the command-line binary (formula) or the desktop app (cask, universal DMG); on Linux only the formula exists.

## Tap and install

```bash
brew tap Mi-Bee-Studio/tap

# CLI / server binary (macOS arm64+amd64, Linux amd64/arm64/armv7)
brew install mibee-nvr

# macOS desktop app (universal DMG)
brew install --cask mibee-nvr
```

Then open <http://127.0.0.1:9090>, or run `mibee-nvr install` to get the tray helper and login autostart.

## Upgrade and uninstall

```bash
brew upgrade mibee-nvr          # or: brew upgrade --cask mibee-nvr
brew uninstall mibee-nvr        # or: brew uninstall --cask mibee-nvr
brew untap Mi-Bee-Studio/tap    # optional, removes the tap
```

## Notes

- The formula tracks GitHub releases: the tap regenerates itself from the latest release (daily workflow, or `scripts/update.sh`).
- Config and data live wherever your `-config` points. The desktop install uses the per-user app data directory (see [Desktop Edition](desktop.md)).
- Homebrew on Linux requires a supported distribution; for native packages use [Linux Packages](install-linux.md) (deb / rpm).
- Docker remains the recommended NAS / always-on path: [Docker Install](install-docker.md).
