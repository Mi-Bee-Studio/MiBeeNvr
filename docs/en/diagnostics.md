# Diagnostics Bundle (support and troubleshooting)

When the NVR misbehaves and you need help, the fastest path is to download a **diagnostics bundle** and attach it. It is generated locally and redacted by default, so it is **safe to paste into a public issue**.

## When to use it

- The UI shows an error but the logs are not conclusive.
- Playback stutters, streams drop, or recordings look wrong.
- Behaviour changed after an upgrade and the environment needs comparing.

## How to get it

While signed in as an administrator:

```bash
curl -u admin:your-password http://<nvr-host>:9090/api/diagnostics/bundle -o mibee-nvr-diag.zip
```

With an active browser session you can also open `http://<nvr-host>:9090/api/diagnostics/bundle` directly; it downloads as a zip.

## What it contains

| File | Contents |
|---|---|
| `manifest.json` | version, SPA build fingerprint, deployment shape, runtime, uptime, CPU count, goroutines |
| `system.json` | total/available memory, cgroup limit, disk total/used |
| `database.json` | row counts (cameras/recordings/AI events/timelapse merges) and database file sizes |
| `config-summary.json` | camera count and protocol mix, recording toggles, retention, HLS concurrency, service switches |
| `README.txt` | the redaction policy |

## What it never contains

- Passwords, tokens, API keys or `ENC:` ciphertext.
- Camera names, URLs, hostnames, serial numbers or IP addresses.
- Recording paths or recording content.
- Log lines (logs contain all of the above).

## Why it is safe to publish

Every string passes through a redaction step first: URL credentials, `mbv_` / `mbs_` tokens, `ENC:` values and IPv4 / IPv6 addresses become `***`. Redaction is deliberately blunt — over-redacting costs a little triage time, leaking a credential does not.

## Notes

- The bundle is **never uploaded** by the NVR; it only exists where you save it.
- For deeper triage, share logs through a private channel (they contain camera names and addresses).
- If you ever see something in the bundle that should not be there, report it as a security issue.
