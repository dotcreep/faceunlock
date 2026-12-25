// Command faceunlock is the terminal tool, the installer and the small helper
// that PAM runs.
package main

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"faceunlock/internal/core"

	"golang.org/x/sys/unix"
)

const usage = `faceunlock <command>
  status                    camera, faces, switches, recent attempts
  add <name>                add your face
  delete <id>               delete one face
  test                      look once and show the score
  on|off <place>            lock, sudo, polkit, login, blink, motion, emitter or all
  measure                   score whoever is in front, for 6 seconds
  threshold <0.363-0.95>    how alike a face must be
  keyring set|forget        open the keyring when you sign in by face
  install [--dry-run]       install the service and PAM lines (needs root)
  refresh                   rebuild copied PAM files after a system update
  uninstall [--purge]       restore PAM and remove (--purge deletes face data)`

func main() {
	if err := run(os.Args[1:]); err != nil {
		if !errors.Is(err, errSilent) {
			fmt.Fprintln(os.Stderr, "faceunlock:", err)
		}
		os.Exit(1)
	}
}

var errSilent = errors.New("")

// pam exits 0 only for a recognised face. Anything else falls through to the
// password. The socket is fixed here, so the environment cannot redirect it.
//
// With secret set, the caller is pam_faceunlock: messages are lines starting
// "I " and a saved password a line starting "S ".
func pam(secret bool) error {
	if os.Getenv("PAM_TYPE") != "auth" || os.Getenv("PAM_USER") == "" {
		return errSilent
	}
	say := func(text string) {
		if secret {
			text = "I " + text
		}
		fmt.Println(text)
	}
	ev, err := core.Call(core.DefaultSocket, core.Request{
		Op: "auth", User: os.Getenv("PAM_USER"), Service: os.Getenv("PAM_SERVICE"), RHost: os.Getenv("PAM_RHOST"), Want: secret,
	}, 10*time.Second, func(ev core.Event) {
		switch {
		case ev.Done:
		case ev.Msg == "looking":
			say("Looking at the camera...")
		case ev.Msg == "looking-blink":
			say("Looking at the camera, blink once...")
		case ev.Msg == "looking-move":
			say("Looking at the camera, blink or turn your head a little...")
		}
	})
	if err != nil || !ev.OK {
		if ev.Attempt != nil {
			say("Face not recognised, use your password")
		}
		return errSilent
	}
	if secret && len(ev.Secret) > 0 {
		os.Stdout.Write(append(append([]byte("S "), ev.Secret...), '\n'))
		clear(ev.Secret)
	}
	return nil
}

// hidden reads one line from the terminal without showing it.
func hidden(prompt string) ([]byte, error) {
	old, err := unix.IoctlGetTermios(0, unix.TCGETS)
	if err != nil {
		return nil, errors.New("run this in a terminal")
	}
	quiet := *old
	quiet.Lflag &^= unix.ECHO
	quiet.Lflag |= unix.ICANON | unix.ISIG
	if err := unix.IoctlSetTermios(0, unix.TCSETS, &quiet); err != nil {
		return nil, err
	}
	defer func() {
		unix.IoctlSetTermios(0, unix.TCSETS, old)
		fmt.Println()
	}()
	fmt.Print(prompt)
	buf := make([]byte, 600)
	n, err := os.Stdin.Read(buf)
	if err != nil {
		return nil, err
	}
	return []byte(strings.TrimSuffix(string(buf[:n]), "\n")), nil
}

func summary(c *core.Config) string {
	return fmt.Sprintf("lock=%t sudo=%t polkit=%t login=%t blink=%t motion=%t emitter=%t threshold=%.2f", c.Lock, c.Sudo, c.Polkit, c.Login, c.Blink, c.Motion, c.Emitter, c.Threshold)
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	cmd, rest := args[0], args[1:]
	arg := func() string {
		if len(rest) == 0 {
			return ""
		}
		return rest[0]
	}
	call := func(req core.Request, each func(core.Event)) (core.Event, error) {
		// Under sudo, act for the person who typed the command.
		if os.Geteuid() == 0 {
			req.User = os.Getenv("SUDO_USER")
		}
		ev, err := core.Call(core.Socket(), req, 0, each)
		if err == nil && !ev.OK && ev.Attempt == nil {
			err = errors.New(ev.Msg)
		}
		return ev, err
	}
	say := func(req core.Request) error {
		ev, err := call(req, nil)
		if err != nil {
			return err
		}
		if ev.Msg != "" {
			fmt.Println(ev.Msg)
		}
		if ev.Config != nil {
			fmt.Println(summary(ev.Config))
		}
		return nil
	}
	switch cmd {
	case "pam":
		return pam(false)
	case "pam-secret":
		return pam(true)
	case "tray":
		return tray()
	case "install":
		return install(arg() == "--dry-run")
	case "refresh":
		return refresh()
	case "uninstall":
		return uninstall(arg() == "--purge")
	case "status":
		ev, err := call(core.Request{Op: "status"}, nil)
		if err != nil {
			return err
		}
		fmt.Printf("camera   %s\nlight    can be set up automatically: %t\nplaces   %s\nkeyring  password saved: %t\n", ev.Camera, ev.Light, summary(ev.Config), ev.Keyring)
		for _, f := range ev.Faces {
			fmt.Printf("face     %s  %s  added %s\n", f.ID, f.Name, f.Added.Format("2006-01-02"))
		}
		for _, a := range ev.Attempts {
			fmt.Printf("attempt  %s  %-6s ok=%-5t score=%.2f %d ms %s\n", a.When.Format("2006-01-02 15:04 MST"), a.Place, a.OK, a.Score, a.Millis, a.Reason)
		}
		return nil
	case "add":
		shown := ""
		return say2(call(core.Request{Op: "enroll", Name: arg()}, func(ev core.Event) {
			if !ev.Done && ev.Msg != shown {
				shown = ev.Msg
				fmt.Println(ev.Msg)
			}
		}))
	case "delete":
		return say(core.Request{Op: "delete", ID: arg()})
	case "test":
		fmt.Println("Look at the camera, then blink or turn your head a little.")
		ev, err := call(core.Request{Op: "test"}, nil)
		if err != nil {
			return err
		}
		a := ev.Attempt
		fmt.Printf("recognised=%t score=%.2f time=%d ms %s\n", a.OK, a.Score, a.Millis, a.Reason)
		if !a.OK {
			return errSilent
		}
		return nil
	case "on", "off":
		return say(core.Request{Op: "set", Place: arg(), On: cmd == "on"})
	case "measure":
		fmt.Println("Look at the camera for 6 seconds...")
		ev, err := call(core.Request{Op: "measure"}, nil)
		if err != nil {
			return err
		}
		s := ev.Scores
		if len(s) == 0 {
			return errors.New("no face seen")
		}
		slices.Sort(s)
		over := 0
		for _, v := range s {
			if v >= ev.Config.Threshold {
				over++
			}
		}
		fmt.Printf("frames=%d lowest=%.2f middle=%.2f highest=%.2f\n%d of %d reach the threshold %.2f\n",
			len(s), s[0], s[len(s)/2], s[len(s)-1], over, len(s), ev.Config.Threshold)
		return nil
	case "threshold":
		v, err := strconv.ParseFloat(arg(), 64)
		if err != nil {
			return errors.New("give a number, such as 0.55")
		}
		return say(core.Request{Op: "threshold", Value: v})
	case "keyring":
		switch arg() {
		case "forget":
			return say(core.Request{Op: "secret-forget"})
		case "set":
			fmt.Println("Your login password is saved encrypted, so signing in by face can open the keyring.\nAnyone with root on this laptop could read it back.")
			first, err := hidden("Login password: ")
			if err != nil {
				return err
			}
			again, err := hidden("Again: ")
			if err != nil {
				return err
			}
			if string(first) != string(again) {
				return errors.New("the two do not match, nothing saved")
			}
			return say(core.Request{Op: "secret-set", Secret: first})
		}
		return errors.New("use: faceunlock keyring set, or keyring forget")
	}
	return errors.New(usage)
}

func say2(ev core.Event, err error) error {
	if err == nil {
		fmt.Println(ev.Msg)
	}
	return err
}
