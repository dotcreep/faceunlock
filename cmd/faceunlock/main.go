// Command faceunlock is the terminal tool, the installer and the small helper
// that PAM runs.
package main

import (
	"errors"
	"fmt"
	"os"
	"time"

	"faceunlock/internal/core"
)

const usage = `faceunlock <command>
  status                    camera, faces, switches, recent attempts
  add <name>                add your face
  delete <id>               delete one face
  test                      look once and show the score
  on|off <place>            lock, sudo, polkit, login or all
  install [--dry-run]       install the service and PAM lines (needs root)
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
func pam() error {
	if os.Getenv("PAM_TYPE") != "auth" || os.Getenv("PAM_USER") == "" {
		return errSilent
	}
	ev, err := core.Call(core.DefaultSocket, core.Request{
		Op: "auth", User: os.Getenv("PAM_USER"), Service: os.Getenv("PAM_SERVICE"), RHost: os.Getenv("PAM_RHOST"),
	}, 7*time.Second, func(ev core.Event) {
		// pam_exec shows these lines in the sign-in prompt.
		if ev.Msg == "looking" && !ev.Done {
			fmt.Println("Looking at the camera...")
		}
	})
	if err != nil || !ev.OK {
		if ev.Attempt != nil {
			fmt.Println("Face not recognised, use your password")
		}
		return errSilent
	}
	return nil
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
	switch cmd {
	case "pam":
		return pam()
	case "tray":
		return tray()
	case "install":
		return install(arg() == "--dry-run")
	case "uninstall":
		return uninstall(arg() == "--purge")
	case "status":
		ev, err := call(core.Request{Op: "status"}, nil)
		if err != nil {
			return err
		}
		c := ev.Config
		fmt.Printf("camera   %s\nplaces   lock=%t sudo=%t polkit=%t login=%t  threshold=%.2f\n", ev.Camera, c.Lock, c.Sudo, c.Polkit, c.Login, c.Threshold)
		for _, f := range ev.Faces {
			fmt.Printf("face     %s  %s  added %s\n", f.ID, f.Name, f.Added.Format("2006-01-02"))
		}
		for _, a := range ev.Attempts {
			fmt.Printf("attempt  %s  %-6s ok=%-5t score=%.2f %d ms %s\n", a.When.Format("2006-01-02 15:04 MST"), a.Place, a.OK, a.Score, a.Millis, a.Reason)
		}
		return nil
	case "add":
		shown := ""
		ev, err := call(core.Request{Op: "enroll", Name: arg()}, func(ev core.Event) {
			if !ev.Done && ev.Msg != shown {
				shown = ev.Msg
				fmt.Println(ev.Msg)
			}
		})
		if err == nil {
			fmt.Println(ev.Msg)
		}
		return err
	case "delete":
		ev, err := call(core.Request{Op: "delete", ID: arg()}, nil)
		if err == nil {
			fmt.Println(ev.Msg)
		}
		return err
	case "test":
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
		ev, err := call(core.Request{Op: "set", Place: arg(), On: cmd == "on"}, nil)
		if err == nil {
			c := ev.Config
			fmt.Printf("lock=%t sudo=%t polkit=%t login=%t\n", c.Lock, c.Sudo, c.Polkit, c.Login)
		}
		return err
	}
	return errors.New(usage)
}
