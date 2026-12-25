package main

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"faceunlock/internal/core"

	"github.com/godbus/dbus/v5"
)

const (
	login1  = "org.freedesktop.login1"
	manager = "/org/freedesktop/login1"
)

func session(bus *dbus.Conn, path dbus.ObjectPath) (core.Session, error) {
	var p map[string]dbus.Variant
	err := bus.Object(login1, path).Call("org.freedesktop.DBus.Properties.GetAll", 0, login1+".Session").Store(&p)
	if err != nil {
		return core.Session{}, err
	}
	str := func(k string) string { v, _ := p[k].Value().(string); return v }
	flag := func(k string) bool { v, _ := p[k].Value().(bool); return v }
	var s core.Session
	if u, ok := p["User"].Value().([]any); ok && len(u) == 2 {
		s.UID, _ = u[0].(uint32)
	}
	s.Graphical = str("Type") == "wayland" || str("Type") == "x11"
	s.Greets = str("Class") == "greeter"
	s.Remote, s.Active, s.Locked = flag("Remote"), flag("Active"), flag("LockedHint")
	return s, nil
}

// gather asks logind about the caller. An error means the face is not used.
func gather(pid int32, service, rhost string, uid uint32) (core.Ask, error) {
	a := core.Ask{Service: service, RHost: rhost, UID: uid}
	bus, err := dbus.SystemBus()
	if err != nil {
		return a, err
	}
	var list []struct {
		ID         string
		UID        uint32
		User, Seat string
		Path       dbus.ObjectPath
	}
	m := bus.Object(login1, manager)
	if err := m.Call(login1+".Manager.ListSessions", 0).Store(&list); err != nil {
		return a, fmt.Errorf("cannot ask logind: %w", err)
	}
	for _, l := range list {
		if s, err := session(bus, l.Path); err == nil {
			a.Sessions = append(a.Sessions, s)
		}
	}
	lid, err := m.GetProperty(login1 + ".Manager.LidClosed")
	if err != nil {
		return a, err
	}
	a.LidClosed, _ = lid.Value().(bool)
	// Desktop terminals run outside any session, so no session is not an error.
	var path dbus.ObjectPath
	if m.Call(login1+".Manager.GetSessionByPID", 0, uint32(pid)).Store(&path) == nil {
		s, err := session(bus, path)
		if err != nil {
			return a, err
		}
		a.Caller = &s
	}
	return a, nil
}

func startTime(pid int32) (uint64, error) {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0, err
	}
	// The command name may hold spaces, so count from the last ")".
	f := strings.Fields(string(b)[strings.LastIndexByte(string(b), ')')+1:])
	if len(f) < 20 {
		return 0, errors.New("unreadable process")
	}
	return strconv.ParseUint(f[19], 10, 64)
}

// authorize asks polkit, which shows the system's password dialog. Without it,
// anyone at an unlocked desktop could add their own face and then use sudo.
func authorize(p peer, action string) error {
	if p.uid == 0 {
		return nil
	}
	bus, err := dbus.SystemBus()
	if err != nil {
		return err
	}
	start, err := startTime(p.pid)
	if err != nil {
		return err
	}
	subject := struct {
		Kind    string
		Details map[string]dbus.Variant
	}{"unix-process", map[string]dbus.Variant{
		"pid":        dbus.MakeVariant(uint32(p.pid)),
		"start-time": dbus.MakeVariant(start),
		"uid":        dbus.MakeVariant(int32(p.uid)),
	}}
	var result struct {
		Authorized, Challenge bool
		Details               map[string]string
	}
	err = bus.Object("org.freedesktop.PolicyKit1", "/org/freedesktop/PolicyKit1/Authority").
		Call("org.freedesktop.PolicyKit1.Authority.CheckAuthorization", 0, subject, action, map[string]string{}, uint32(1), "").
		Store(&result)
	if err != nil {
		return fmt.Errorf("polkit: %w", err)
	}
	if !result.Authorized {
		return errors.New("not authorised")
	}
	return nil
}
