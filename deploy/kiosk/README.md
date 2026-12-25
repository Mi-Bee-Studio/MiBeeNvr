# Wall kiosk (dedicated screen)

Turns any screen with a Chromium browser into an always-on MiBee NVR wall:
autostart, no login prompt, fullscreen, no distracting chrome.

The SPA does the visual part. In **Settings → Surveillance wall** enable
**Wall mode** (off by default, per browser): it hides the app header and the
wall toolbar and fits the camera grid to the screen while keeping every
tile's aspect ratio. The chrome comes back from the top edge, a tap, or the
`H` key. Entering browser fullscreen has the same effect even without the
setting. The same panel also has the opt-in **Low-power optimization** toggle.

`#/surveillance?kiosk=1` remains available as a one-shot override.

## Install on the device

```sh
sudo apt install chromium nodejs        # Node 22+ (built-in WebSocket)
mkdir -p ~/.config/mibee-wall ~/.local/share/mibee-wall
cp deploy/kiosk/mibee-wall-kiosk.sh deploy/kiosk/kiosk-bootstrap.mjs ~/.local/share/mibee-wall/
cp deploy/kiosk/kiosk.env.example ~/.config/mibee-wall/kiosk.env
chmod +x ~/.local/share/mibee-wall/mibee-wall-kiosk.sh
chmod 600 ~/.config/mibee-wall/kiosk.env   # it holds the NVR password
$EDITOR ~/.config/mibee-wall/kiosk.env
```

Autostart on the desktop session (labwc example):

```sh
mkdir -p ~/.config/labwc
echo '~/.local/share/mibee-wall/mibee-wall-kiosk.sh &' >> ~/.config/labwc/autostart
```

Reboot (or run the script once) and the wall comes up fullscreen.

## Notes

- **Login**: the launcher logs in through the normal NVR login endpoint and
  stores the session token in the kiosk browser profile. It re-logs in when the
  token is rejected (an NVR restart invalidates tokens) and keeps the wall open
  while the NVR is merely unreachable.
- **Security**: the env file contains the NVR password. Keep it `0600` and use
  a dedicated low-traffic LAN. The debugging port binds to `127.0.0.1` only.
- **Low-power**: on a dense wall the SPA decodes only keyframes for thumbnail
  tiles (one still every few seconds), disables browser-side AI inference,
  renders canvases at display resolution, and keeps one tile at full rate.
  A Pi-class box stays usable instead of pinning all cores.
- **Exit**: there is no exit button by design. Stop the script (or the
  autostart entry) to leave kiosk mode; the top-edge chrome still gives access
  to every NVR page.