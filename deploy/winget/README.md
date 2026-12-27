# winget package (MiBee.NVR)

Manifests for the Windows x64 per-user install (`Setup.exe install` is the silent switch; the ARP entry lives under HKCU). Validate with:

```powershell
winget validate --manifest manifests/m/MiBee/NVR/0.16.3
```

## Why the first submission is manual

The `winget-submit` job in `.github/workflows/release.yml` only **bumps an existing package** (`microsoft/winget-pkgs`) — it checks the package tree and skips with a notice until the package exists. The first version must be merged manually:

1. Copy `manifests/m/MiBee/NVR/0.16.3/` into a fork of `microsoft/winget-pkgs` at the same path.
2. Open a PR titled `New package: MiBee.NVR version 0.16.3`.
3. Sign the Microsoft CLA when the bot asks (one-time, by the account owner).

After that PR merges, every GitHub release is submitted automatically by the workflow using the `WINGET_PAT` secret (fork owner: `mickeyzzc`).
