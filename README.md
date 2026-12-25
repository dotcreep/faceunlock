# faceunlock

Face sign-in for Linux with an infrared camera: unlock the GNOME lock screen, sign in, approve `sudo` and answer admin dialogs by looking at the laptop. Written in Go.

> **Status: early.** Developed and tried on one machine (ThinkPad T490, Fedora 45, GNOME 51). It changes PAM configuration, so read [Security](#security) before installing.

## Features

- Lock screen, sign-in after boot, `sudo` and polkit dialogs, each switched on or off separately
- Your password always works: the face check can only add a way in, never remove one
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
sudo dnf install golang gcc-c++ opencv-devel gtk4-devel libadwaita-devel gobject-introspection-devel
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
faceunlock on|off <place>         lock, sudo, polkit, login or all
```

## How it works

| Part | Job |
|---|---|
| `faceunlockd` | Root service that owns the camera, the models and the encrypted faces |
| `faceunlock` | Terminal tool, installer, and the helper that PAM runs through `pam_exec` |
| `faceunlock-settings` | Settings window |
| `faceunlock tray` | Per-user service that shows when the camera is on |

PAM calls the helper, which asks the service over a Unix socket. The service checks the caller, detects the face with [YuNet](https://github.com/opencv/opencv_zoo/tree/main/models/face_detection_yunet), compares it with [SFace](https://github.com/opencv/opencv_zoo/tree/main/models/face_recognition_sface) through OpenCV, and needs two matching frames within four seconds.

## Security

- The PAM line is `sufficient`: if the face check fails in any way, the password prompt follows.
- Faces are stored as number vectors, encrypted with AES-256-GCM. The key is sealed with `systemd-creds` to the host key and TPM (host key only, with a warning, if there is no TPM).
- The face is refused for remote requests, with the lid closed, and for `sudo` or polkit while the desktop is locked. Three failed looks in a minute pause it.
- Adding or deleting a face, or changing where it is used, asks polkit for your password or an already accepted face.

Know the limits:

- **This is weaker than a strong password, Face ID or Windows Hello.** There is no depth or liveness detection, so an infrared print of your face might be accepted.
- The match threshold (0.50) has not been evaluated against a set of other people's faces.
- Face sign-in does not unlock the GNOME keyring.
- The installer creates `/etc/pam.d/polkit-1` and `/etc/pam.d/gdm-password` as copies of the vendor files, so vendor updates to those two are not picked up until you uninstall.

## Uninstall

```sh
sudo faceunlock uninstall             # restores the PAM files
sudo faceunlock uninstall --purge     # also deletes face data and the key
```

## Development

```sh
make test                                               # unit tests, no camera needed
FACEUNLOCK_CAMERA=1 go test -v ./internal/vision ./cmd/faceunlockd   # with the camera; look at it
```

## License

[MIT](LICENSE). The models are not part of this repository; the build downloads them from OpenCV Zoo under their own licenses (YuNet: MIT, SFace: Apache-2.0).
