package main

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"faceunlock/internal/core"
)

const (
	libexec  = "/usr/local/libexec/faceunlock"
	share    = "/usr/local/share/faceunlock"
	keyFile  = "/etc/faceunlock/key.cred"
	unitFile = "/etc/systemd/system/faceunlockd.service"
	policy   = "/usr/share/polkit-1/actions/io.github.faceunlock.policy"
	desktop  = "/usr/local/share/applications/io.github.faceunlock.desktop"
	trayUnit = "/etc/systemd/user/faceunlock-tray.service"
	// semodule takes the module name from the file name.
	selinuxModule = share + "/faceunlock.cil"
)

var pamServices = []string{"sudo", "polkit-1", "gdm-password"}

// files maps each file of the build folder to its place on the system.
var files = []struct {
	from, to string
	mode     os.FileMode
}{
	{"bin/faceunlock", libexec + "/faceunlock", 0o755},
	{"bin/faceunlockd", libexec + "/faceunlockd", 0o755},
	{"bin/faceunlock-settings", "/usr/local/bin/faceunlock-settings", 0o755},
	{"models/face_detection_yunet_2023mar.onnx", share + "/face_detection_yunet_2023mar.onnx", 0o644},
	{"models/face_recognition_sface_2021dec.onnx", share + "/face_recognition_sface_2021dec.onnx", 0o644},
	{"packaging/faceunlockd.service", unitFile, 0o644},
	{"packaging/io.github.faceunlock.policy", policy, 0o644},
	{"packaging/io.github.faceunlock.desktop", desktop, 0o644},
	{"packaging/faceunlock-tray.service", trayUnit, 0o644},
	{"bin/pam_faceunlock.so", libexec + "/pam_faceunlock.so", 0o755},
	{"packaging/faceunlock.cil", selinuxModule, 0o644},
	{"packaging/faceunlock-refresh.service", "/etc/systemd/system/faceunlock-refresh.service", 0o644},
	{"packaging/faceunlock-refresh.path", "/etc/systemd/system/faceunlock-refresh.path", 0o644},
}

const cliLink = "/usr/local/bin/faceunlock"

// source is the build folder: the parent of the bin folder this program runs from.
func source() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.Dir(filepath.Dir(exe)), nil
}

// pamTarget gives the file to edit and its current text. Files that only exist
// in /usr/lib/pam.d are copied to /etc/pam.d, which takes priority.
func pamTarget(name string) (path, text string, copied bool, err error) {
	path = "/etc/pam.d/" + name
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		vendor := "/usr/lib/pam.d/" + name
		b, err = os.ReadFile(vendor)
		return path, core.CopiedTag + vendor + "\n" + string(b), true, err
	}
	return path, string(b), false, err
}

func systemctl(args ...string) error {
	c := exec.Command("/usr/bin/systemctl", args...)
	c.Stdout, c.Stderr = os.Stdout, os.Stderr
	return c.Run()
}

// userSystemctl acts on the desktop of the person who typed sudo.
func userSystemctl(args ...string) error {
	name := os.Getenv("SUDO_USER")
	if name == "" {
		return errors.New("no desktop user")
	}
	return systemctl(append([]string{"--user", "--machine=" + name + "@.host"}, args...)...)
}

func selinux() bool {
	_, err := os.Stat("/sys/fs/selinux/enforce")
	return err == nil
}

func semodule(args ...string) error {
	c := exec.Command("/usr/sbin/semodule", args...)
	c.Stdout, c.Stderr = os.Stdout, os.Stderr
	return c.Run()
}

func makeKey() error {
	if _, err := os.Stat(keyFile); err == nil {
		return nil // keep it, or saved faces become unreadable
	}
	key := make([]byte, 32)
	rand.Read(key)
	with := "--with-key=host+tpm2"
	if exec.Command("/usr/bin/systemd-analyze", "has-tpm2", "--quiet").Run() != nil {
		with = "--with-key=host"
		fmt.Println("warning: no usable TPM, the key is protected by the host key only")
	}
	if err := os.MkdirAll(filepath.Dir(keyFile), 0o700); err != nil {
		return err
	}
	c := exec.Command("/usr/bin/systemd-creds", "encrypt", with, "--name=faceunlock.key", "-", keyFile)
	c.Stdin, c.Stderr = bytes.NewReader(key), os.Stderr
	return c.Run()
}

// refresh rebuilds our copies of vendor PAM files, so system updates to them
// are not lost. It only touches files that carry our tag.
func refresh() error {
	for _, name := range pamServices {
		path, vendor := "/etc/pam.d/"+name, "/usr/lib/pam.d/"+name
		old, err := os.ReadFile(path)
		if err != nil || !strings.HasPrefix(string(old), core.CopiedTag) {
			continue
		}
		b, err := os.ReadFile(vendor)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		text, ok := core.PamCopy(vendor, string(b), name)
		if !ok {
			// Better no face sign-in than a stale or broken file.
			fmt.Println("removing", path, ": the system file has no auth rule")
			err = os.Remove(path)
		} else if text != string(old) {
			fmt.Println("updating", path)
			err = core.WriteFile(path, []byte(text), 0o644)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func install(dry bool) error {
	src, err := source()
	if err != nil {
		return err
	}
	for _, f := range files {
		if _, err := os.Stat(filepath.Join(src, f.from)); err != nil {
			return fmt.Errorf("not built: %w (run make first)", err)
		}
	}
	// Read and check every PAM file before anything is changed.
	type edit struct {
		name, path, text string
		exists           bool
	}
	var edits []edit
	for _, name := range pamServices {
		path, text, copied, err := pamTarget(name)
		if err != nil {
			return fmt.Errorf("PAM file of %s: %w", name, err)
		}
		out, ok := core.PamAdd(text, core.PamLine(name))
		if !ok {
			return fmt.Errorf("no auth rule in %s, nothing was changed", path)
		}
		edits = append(edits, edit{name, path, out, !copied})
	}
	if dry {
		for _, f := range files {
			fmt.Println("copy    ", f.to)
		}
		fmt.Println("link    ", cliLink, "\ncreate  ", keyFile, "(if missing)\nenable   faceunlockd.service\nadd      SELinux rule for the login screen (if SELinux is on)\nenable   faceunlock-refresh.path and .service\nenable   faceunlock-tray.service for every user, start it now")
		for _, e := range edits {
			how := "add one line to"
			if !e.exists {
				how = "create with one added line"
			}
			fmt.Printf("%s %s:\n  %s\n", how, e.path, core.PamLine(e.name))
		}
		return nil
	}
	if os.Geteuid() != 0 {
		return errors.New("run with sudo")
	}
	for _, f := range files {
		b, err := os.ReadFile(filepath.Join(src, f.from))
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(f.to), 0o755); err != nil {
			return err
		}
		if err := core.WriteFile(f.to, b, f.mode); err != nil {
			return err
		}
	}
	os.Remove(cliLink)
	if err := os.Symlink(libexec+"/faceunlock", cliLink); err != nil {
		return err
	}
	if err := makeKey(); err != nil {
		return fmt.Errorf("key: %w", err)
	}
	// Before the restart, so the socket is created with its new label.
	if selinux() {
		fmt.Println("adding the SELinux rule for the login screen (takes a moment)")
		if err := semodule("-i", selinuxModule); err != nil {
			return fmt.Errorf("SELinux rule: %w", err)
		}
	}
	// systemd refuses to start a service that just failed several times.
	// An error here only means there was nothing to clear.
	exec.Command("/usr/bin/systemctl", "reset-failed", "faceunlockd.service").Run()
	for _, args := range [][]string{{"daemon-reload"}, {"enable", "faceunlockd.service"}, {"restart", "faceunlockd.service"}, {"enable", "faceunlock-refresh.service"}, {"enable", "--now", "faceunlock-refresh.path"}} {
		if err := systemctl(args...); err != nil {
			// A wrong SELinux rule must not leave the service down: without
			// it, sudo and admin dialogs still work.
			if args[0] == "restart" && selinux() && semodule("-r", "faceunlock") == nil {
				fmt.Println("removed the SELinux rule again and restarting the service")
				systemctl("reset-failed", "faceunlockd.service")
				systemctl("restart", "faceunlockd.service")
			}
			return err
		}
	}
	// PAM last: a failure above leaves sign-in untouched.
	stamp := time.Now().Format("20060102-150405")
	for _, e := range edits {
		if e.exists {
			old, err := os.ReadFile(e.path)
			if err != nil {
				return err
			}
			if string(old) == e.text {
				continue
			}
			if err := os.WriteFile("/etc/faceunlock/"+filepath.Base(e.path)+".bak-"+stamp, old, 0o600); err != nil {
				return err
			}
		}
		if err := core.WriteFile(e.path, []byte(e.text), 0o644); err != nil {
			return err
		}
		fmt.Println("updated", e.path)
	}
	if err := systemctl("--global", "enable", "faceunlock-tray.service"); err != nil {
		return err
	}
	// Start it in the running desktop too, so no logout is needed.
	if err := userSystemctl("daemon-reload"); err == nil {
		err = userSystemctl("restart", "faceunlock-tray.service")
		if err != nil {
			fmt.Println("warning: tray icon not started:", err)
		}
	}
	fmt.Println("Installed. New places stay off until you turn them on.")
	return nil
}

func uninstall(purge bool) error {
	if os.Geteuid() != 0 {
		return errors.New("run with sudo")
	}
	// Stop rebuilding the copies before removing them.
	if err := systemctl("disable", "--now", "faceunlock-refresh.path", "faceunlock-refresh.service"); err != nil {
		fmt.Println("refresh was not enabled")
	}
	// PAM first, so nothing calls a program that is about to go.
	for _, name := range pamServices {
		path := "/etc/pam.d/" + name
		b, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if strings.HasPrefix(string(b), core.CopiedTag) {
			err = os.Remove(path)
		} else if out := core.PamRemove(string(b)); out != string(b) {
			err = core.WriteFile(path, []byte(out), 0o644)
		}
		if err != nil {
			return err
		}
	}
	userSystemctl("stop", "faceunlock-tray.service") // not running is fine
	if err := systemctl("--global", "disable", "faceunlock-tray.service"); err != nil {
		fmt.Println("tray was not enabled")
	}
	if err := systemctl("disable", "--now", "faceunlockd.service"); err != nil {
		fmt.Println("service was not running")
	}
	if selinux() {
		if err := semodule("-r", "faceunlock"); err != nil {
			fmt.Println("SELinux rule was not installed")
		}
	}
	paths := []string{cliLink}
	for _, f := range files {
		paths = append(paths, f.to)
	}
	for _, p := range paths {
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	os.Remove(libexec)
	os.Remove(share)
	if purge {
		if err := errors.Join(os.RemoveAll("/var/lib/faceunlock"), os.RemoveAll("/etc/faceunlock")); err != nil {
			return err
		}
	}
	fmt.Println("Removed. Sign-in works as before.")
	return systemctl("daemon-reload")
}
