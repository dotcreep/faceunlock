# faceunlock

Face sign-in for Linux with an infrared camera: unlock the GNOME lock screen, sign in, approve `sudo` and answer admin dialogs by looking at the laptop. Written in Go.

> **Status: early.** Developed and tried on one machine (ThinkPad T490, Fedora 45, GNOME 51). It changes PAM configuration, so read [Security](#security) before installing.

## Features

- Lock screen, sign-in after boot, `sudo` and polkit dialogs, each switched on or off separately
- Your password always works: the face check can only add a way in, never remove one
- Liveness check: a blink or a small head turn, so that a printed photo is not enough
- Turns on the infrared light of Windows Hello cameras itself, with no extra tool
- Optionally opens the GNOME keyring when you sign in by face
- Face data encrypted by default; no pictures are stored
- Settings app built with GTK 4 and libadwaita
- A tray icon and notification only while the camera is in use
- Takes effect without logout or reboot

## Requirements

- An infrared camera (a video device that offers only greyscale)
- Linux with systemd, PAM (`pam_exec`), logind and polkit
- GNOME for the lock screen and login integration
- For the tray icon, the [AppIndicator extension](https://extensions.gnome.org/extension/615/appindicator-support/); notifications work without it

On Fedora, install the build dependencies:

```sh
sudo dnf install golang gcc-c++ opencv-devel gtk4-devel libadwaita-devel gobject-introspection-devel pam-devel libxcrypt-devel
```

## Install

```sh
git clone https://github.com/dotcreep/faceunlock.git
cd faceunlock
make all                              # downloads and verifies the models; the first build takes many minutes
./bin/faceunlock install --dry-run    # lists every change
sudo ./bin/faceunlock install
```

Keep a root shell (`sudo -i`) open while you install and try it for the first time.

Then open **Face Unlock** (or run `faceunlock-settings`), add your face, test it, and turn on the places you want. Start with `sudo` and check it with `sudo -k; sudo true`.

## Command line

```text
faceunlock status                 camera, faces, switches, recent attempts
faceunlock add <name>             add your face
faceunlock delete <id>            delete one face
faceunlock test                   look once and show the score
faceunlock on|off <place>         lock, sudo, polkit, login, blink, motion, emitter or all
faceunlock measure                score whoever is in front, for 6 seconds
faceunlock threshold <value>      how alike a face must be (default 0.50)
faceunlock keyring set|forget     open the keyring when you sign in by face
```

## How it works

| Part | Job |
|---|---|
| `faceunlockd` | Root service that owns the camera, the models and the encrypted faces |
| `faceunlock` | Terminal tool, installer, and the helper that PAM runs through `pam_exec` |
| `faceunlock-settings` | Settings window |
| `faceunlock tray` | Per-user service that shows when the camera is on |
| `pam_faceunlock.so` | Small PAM module for GDM, which can hand a saved password on to the keyring |

PAM calls the helper, which asks the service over a Unix socket. The service checks the caller, detects the face with [YuNet](https://github.com/opencv/opencv_zoo/tree/main/models/face_detection_yunet), compares it with [SFace](https://github.com/opencv/opencv_zoo/tree/main/models/face_recognition_sface) through OpenCV, and needs two matching frames and a sign of life:

- **A blink:** both eyes stop looking like they did a moment before, and then return.
- **A head turn:** the eyes and mouth corners are nearly flat, so they predict where the nose of a flat picture would be after any move or tilt. A real nose sticks out and leaves that place when the head turns about 15 degrees.

`faceunlock off motion` asks for a blink only. `faceunlock off blink` drops the check.

## Infrared light

Many laptop cameras keep their infrared light off until the host asks for it, so Linux sees black pictures. Before every look the service sets the control Microsoft documents for this (`MSXU_CONTROL_FACE_AUTHENTICATION`), only to a value the camera reports as supported. Nothing else is written, and `faceunlock off emitter` turns this off.

If `faceunlock status` says the light cannot be set up automatically and the picture stays black, your camera uses a vendor-specific control. [linux-enable-ir-emitter](https://github.com/EmixamPP/linux-enable-ir-emitter) can search for it; read its warnings first.

## Keyring

Signing in by face gives GNOME no password, so the keyring stays locked. To open it, run `faceunlock keyring set` (or use the settings window). Your login password is then stored encrypted, released only to the GDM login running as root, checked against `/etc/shadow`, and passed to the normal password rules. After you change your password, save it again; an old one is ignored.

**This is a real trade-off:** anyone with root on the machine can recover the saved password. Leave it unset if that is not acceptable.

## Choosing the threshold

Run `faceunlock measure` yourself in different light, then ask other people to sit in front while you run it again. Set the threshold above their highest score and below your usual one:

```sh
faceunlock threshold 0.6
```

## Security

- The PAM line is `sufficient`: if the face check fails in any way, the password prompt follows.
- Faces are stored as number vectors, encrypted with AES-256-GCM. The key is sealed with `systemd-creds` to the host key and TPM (host key only, with a warning, if there is no TPM).
- The face is refused for remote requests, with the lid closed, and for `sudo` or polkit while the desktop is locked. Three failed looks in a minute pause it.
- Adding or deleting a face, or changing where it is used, asks polkit for your password or an already accepted face.

Know the limits:

- **This is weaker than a strong password, Face ID or Windows Hello.** There is no depth sensing. The liveness check stops a flat photo, but a printed face with the eyes cut out held over a real person, or a print bent into a curve or a mask, could pass it. `faceunlock off motion` removes the head turn, which is the easier of the two to fool with a bent print.
- The default threshold (0.50) has not been evaluated against a large set of faces. Measure it with the people around you.
- The installer creates `/etc/pam.d/polkit-1` and `/etc/pam.d/gdm-password` from the vendor files. They are rebuilt automatically when a system update changes the originals; edits you make to these two copies are overwritten.
- With SELinux, the installer adds a small rule (`packaging/faceunlock.cil`) so the login and lock screens may reach the service. It lets the login screen domain (`xdm_t`) write to generic sockets under `/run` and connect to unconfined services, which is wider than face unlock strictly needs.
- If GDM sign-in ever misbehaves, switch to a text console (Ctrl+Alt+F3), sign in with your password and run `sudo faceunlock uninstall`.

## Uninstall

```sh
sudo faceunlock uninstall             # restores the PAM files
sudo faceunlock uninstall --purge     # also deletes face data and the key
```

## Development

```sh
make test                                               # unit tests and the PAM module, no camera or root needed
FACEUNLOCK_CAMERA=1 go test -v ./internal/vision ./cmd/faceunlockd   # with the camera; look at it
```

## License

[MIT](LICENSE). The models are not part of this repository; the build downloads them from OpenCV Zoo under their own licenses (YuNet: MIT, SFace: Apache-2.0).
