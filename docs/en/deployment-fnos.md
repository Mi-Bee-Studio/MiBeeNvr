# Deploy on 飞牛 fnOS

> Install MiBee NVR on fnOS via a `.fpk` package. Two editions ship per release:
> an **offline** `.fpk` (both arch images docker-saved into the package — installs
> with no registry pull, ideal where ghcr.io is slow) and an **online** `.fpk`
> (tiny — pulls the image at start, auto-selecting ghcr vs the Alibaba Cloud ACR
> mirror by latency). No backend code changes; the package wraps the multi-arch
> Docker image.

## Why host networking

ONVIF WS-Discovery uses UDP multicast (`239.255.255.250:3702`), which Docker's default bridge blocks. The package runs the container with `network_mode: host` so camera auto-discovery works. The manifest uses `service_port=${wizard_port}` + `checkport=true` (fnOS 1.2.1200+): the install wizard picks the web port and the app center checks it before start. Other listeners are not declared: services such as RTSP output (8554) and FTP (2121) are off by default and can be enabled in **Web UI → Settings → Services**. The install wizard's public-IPv6 option is off by default, so the web server and any service enabled later bind IPv4 `0.0.0.0` only; enable it in the wizard only if you need public IPv6 access. If a port conflicts after install, change the web port via **Web UI → Settings → General → "Web UI port"** or change FTP settings in **Settings → Services**.

## Offline vs online edition

| | Offline `.fpk` | Online `.fpk` |
|---|---|---|
| Size | ~150 MB (both arch images bundled) | ~65 KB |
| Install network | none (loads bundled image) | needs internet (pulls at start) |
| Image source | bundled tar | auto: ghcr (overseas) / ACR (China, faster) |
| Use when | ghcr pull is slow/blocked | network is fine, want a tiny package |

Both are on the [release page](https://github.com/Mi-Bee-Studio/MiBeeNvr/releases):
`mibee-nvr-fnos-<ver>.fpk` (offline) and `mibee-nvr-fnos-online-<ver>.fpk` (online).

## How the package works (important)

The package does **not** use fnOS's `docker-project` resource — that would make
fnOS run `docker compose up` during install, *before* the offline image can be
loaded, so the pull fails. Instead `cmd/main` owns the full container lifecycle:

- **start**: (offline) `docker load` the bundled arch tar → `docker run --network host`;
  (online) probe ghcr vs ACR latency → `docker pull` → `docker run`
- **stop**: `docker stop` + `docker rm`
- **status**: `docker inspect`

`cmd/main` is **dual-mode**: a bundled tar under `${TRIM_APPDEST}/images/` selects the
offline path, its absence selects the online pull path — one script serves both
packages, and switching editions across upgrades is seamless.

So `app/docker/docker-compose.yaml` is effectively vestigial (kept for
readability); `cmd/main` is the real entry point. `config/privilege` runs as
the **package** user with `join-groups: ["docker"]` for Docker socket access;
the long-running service is the container's UID 1000, not root. `config/resource`
is `{}` (no docker-project).

## Timezone

`cmd/main` follows the fnOS host system timezone automatically when starting
the container: it reads `/etc/timezone` (or `timedatectl`) and passes `-e TZ`,
plus a read-only `/etc/localtime` mount (the image ships tzdata). Recording
folder/file names are bucketed in the container's local time, so with default
settings installs get NAS-local naming out of the box; picking an explicit
timezone in the app settings and restarting makes disk naming follow it too
(existing folder names are not renamed retroactively).

## Architecture note (x86)

`cmd/main` maps `TRIM_SYS_ARCH` to the image arch: `x86` (fnOS's label for
x86_64, alongside `x86_64`/`amd64`/`x64`) → amd64, and
`aarch64`/`arm64`/`armv8*`/`arm` → arm64 (the arm64 image runs fine on a 64-bit
kernel) — fixing [#311](https://github.com/Mi-Bee-Studio/MiBeeNvr/issues/311)
where x86 fnOS hosts couldn't start (the arch variable was empty, producing
`mibee-nvr-.tar`). No armv7 image is bundled (fnOS ships no 32-bit ARM product).

## Package source

Lives in [`deploy/fnos/`](../../deploy/fnos); both editions build from the same
source — `cmd/main` is dual-mode (bundled tar → `docker load`; no tar → probe
and `docker pull`); the online build simply omits `app/images/`.

## Build the `.fpk`

Install [`fnpack`](https://github.com/ckcoding/fnnas-docs/blob/main/docs/cli/fnpack.md), then:

```bash
./deploy/fnos/build.sh 0.17.0              # offline: needs both arch images built locally
./deploy/fnos/build.sh --online 0.13.0    # online: no images bundled, no docker needed
```

The version must be `X.Y.Z` (fnOS rejects pre-release suffixes) **and** must equal
the image tag — a mismatch produces a misleading `manifest unknown`. `build.sh`
writes the same version into both `manifest` and the compose `${VERSION}`.
Release packages are signed by CI with the developer certificate; local builds
without a certificate must set `FNPACK_BUILD_ARGS=--nosign` (not for submission).

## Install / publish

- **Local test:** fnOS → 应用中心 → 手动安装 → select the generated `.fpk`.
- **Publish to the store:** create the app in the [fnOS developer console](https://developer.fnnas.com/console),
  upload the `.fpk` signed with the current developer certificate, add screenshots
  and review notes, and submit; after approval, publish it manually. CI reads the
  signing material from the `fnos-release` GitHub Environment
  (`FNOS_SIGNING_KEY` / `FNOS_SIGNING_CERT`); the private key is never committed.
  See [fnOS publish docs](https://developer.fnnas.com/docs/quick-started/publish-application).

## Uninstall, reinstall, and where the config lives

Uninstalling without checking **删除应用数据** (delete app data) keeps the app
data volume — recordings, DB, and `mibee-nvr.yaml` all persist, and a reinstall
reuses the old config. Find the host-side mount source via
`docker inspect mibee-nvr` (the source of `/data`); the config file is at
`<that path>/mibee-nvr.yaml`.

The storage path must be a **container-side** path (default `/data`), never a
HOST path like `/vol1/...` — the container has no such mount and the non-root
process cannot create it. Older builds (≤ v0.11.0) did not validate this in the
setup wizard; a config with a host path crash-looped the next restart on
`mkdir: permission denied`
([#434](https://github.com/Mi-Bee-Studio/MiBeeNvr/issues/434)). Current builds
defend twice: the wizard probes creatability before saving, and at startup an
unusable `root_dir` inside a container logs an ERROR and falls back to the data
volume instead of crash-looping. To unbrick an old install: uninstall with
"delete app data" checked, or edit `storage.root_dir` back to `/data` in the
data volume's `mibee-nvr.yaml` and restart the container.

## Update flow

Bump `manifest.version` + image tag, rebuild the `.fpk`; the platform runs
`upgrade_init`/`upgrade_callback` then restarts. Recordings/DB/config under the
app data dir persist across upgrades.

## Icons

`ICON.PNG` / `ICON_256.PNG` use the brand PNGs from `docs/brand/`
(PNG only, SVG not supported).

## Migrating from the Docker edition to the native edition

The store ships both a Docker-packaged edition (`.fpk`) and a native edition;
their data directories are not interchangeable — uninstalling the Docker
edition and installing the native one does not carry the config or camera list
over. Do one backup/restore round trip:

1. **Before migrating (Docker edition still running)** export a backup
   (config + DB index, no recording files): Web UI → Settings → Backup, or:

   ```bash
   curl -u admin:yourpassword "http://<NVR-IP>:9090/api/backup?include_secrets=1" -o nvr-backup.tar.gz
   ```

   `include_secrets=1` keeps camera credentials and the rest of the full
   config — required for a migration; guard the backup file accordingly.

2. **Install the native edition** and finish first-run setup.
3. **Restore the backup**: Web UI → Settings → Backup → Restore, or:

   ```bash
   curl -u admin:yourpassword -F backup=@nvr-backup.tar.gz http://<NVR-IP>:9090/api/backup/restore
   ```

   Once validated the files are staged as `*.restore-pending` and installed automatically on the next service restart (or reboot) — see the restore section of [backup & restore](backup-restore.md).

4. **Recording files are not in the backup**. To keep history, copy the whole
   recordings root from the Docker data volume (default `/data/recordings`;
   `docker inspect mibee-nvr` shows the host-side source of `/data`) into the
   native edition's recordings root with the relative layout unchanged; if the
   location differs, rebuild the index afterwards with the `repair` commands.
   Skip this step if you only want the config.
5. **Finish**: confirm every camera is online, then uninstall the Docker
   edition (check "delete app data" to reclaim the space).

See [backup & restore](backup-restore.md) for the mechanics.
