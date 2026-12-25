package main

import (
	"log"
	"os/exec"
	"time"

	"faceunlock/internal/core"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"
	"github.com/godbus/dbus/v5/prop"
)

const (
	sniPath  = dbus.ObjectPath("/StatusNotifierItem")
	sniIface = "org.kde.StatusNotifierItem"
	// A look takes about a second: keep the icon long enough to be seen.
	minShown = 1500 * time.Millisecond
)

type item struct{}

func (item) Activate(x, y int32) *dbus.Error {
	cmd := exec.Command("/usr/local/bin/faceunlock-settings")
	if cmd.Start() == nil {
		go cmd.Wait()
	}
	return nil
}
func (item) SecondaryActivate(x, y int32) *dbus.Error { return nil }
func (item) ContextMenu(x, y int32) *dbus.Error       { return nil }
func (item) Scroll(d int32, o string) *dbus.Error     { return nil }

// showIcon puts an icon in the tray. It disappears when the returned connection
// is closed, so nothing is shown while the camera is off.
func showIcon(title string) (*dbus.Conn, error) {
	bus, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, err
	}
	props := map[string]*prop.Prop{}
	for name, value := range map[string]any{
		"Category": "Hardware", "Id": "faceunlock", "Title": title, "Status": "Active",
		"IconName": "camera-web-symbolic", "ItemIsMenu": false,
	} {
		props[name] = &prop.Prop{Value: value, Emit: prop.EmitFalse}
	}
	exported, err := prop.Export(bus, sniPath, prop.Map{sniIface: props})
	if err == nil {
		err = bus.Export(item{}, sniPath, sniIface)
	}
	if err == nil {
		err = bus.Export(introspect.NewIntrospectable(&introspect.Node{Interfaces: []introspect.Interface{
			introspect.IntrospectData, prop.IntrospectData,
			{Name: sniIface, Methods: introspect.Methods(item{}), Properties: exported.Introspection(sniIface)},
		}}), sniPath, "org.freedesktop.DBus.Introspectable")
	}
	if err == nil {
		err = bus.Object("org.kde.StatusNotifierWatcher", "/StatusNotifierWatcher").
			Call("org.kde.StatusNotifierWatcher.RegisterStatusNotifierItem", 0, string(sniPath)).Err
	}
	if err != nil {
		bus.Close()
		return nil, err
	}
	return bus, nil
}

func notify(bus *dbus.Conn, replaces uint32, summary, body string) uint32 {
	var id uint32
	err := bus.Object("org.freedesktop.Notifications", "/org/freedesktop/Notifications").Call(
		"org.freedesktop.Notifications.Notify", 0, "Face Unlock", replaces, "camera-web-symbolic", summary, body,
		[]string{}, map[string]dbus.Variant{"transient": dbus.MakeVariant(true)}, int32(3000)).Store(&id)
	if err != nil {
		log.Print("notification: ", err)
	}
	return id
}

var placeNames = map[string]string{
	"lock": "Lock screen", "login": "Sign in", "sudo": "sudo", "polkit": "Admin dialog", "test": "Test", "enroll": "Adding a face",
}

type indicator struct {
	bus   *dbus.Conn // notifications
	icon  *dbus.Conn
	id    uint32
	since time.Time
}

func (in *indicator) show(ev core.Event) {
	if ev.Busy {
		in.hide()
		in.since = time.Now()
		title := "Camera in use: " + placeNames[ev.Place]
		icon, err := showIcon(title)
		if err != nil {
			log.Print("tray icon: ", err) // no tray extension: notifications still work
		}
		in.icon = icon
		in.id = notify(in.bus, in.id, "Looking at the camera", placeNames[ev.Place])
		return
	}
	result := "Face not recognised"
	switch {
	case ev.Place == "enroll" && ev.OK:
		result = "Face saved"
	case ev.Place == "enroll":
		result = "Face not saved"
	case ev.OK:
		result = "Face recognised"
	}
	in.id = notify(in.bus, in.id, result, placeNames[ev.Place]+", camera off")
	time.Sleep(time.Until(in.since.Add(minShown)))
	in.hide()
}

func (in *indicator) hide() {
	if in.icon != nil {
		in.icon.Close()
		in.icon = nil
	}
}

// tray runs in each desktop session and shows when the camera is on.
func tray() error {
	bus, err := dbus.ConnectSessionBus()
	if err != nil {
		return err
	}
	defer bus.Close()
	in := &indicator{bus: bus}
	for {
		// timeout 0: the connection stays open while nothing happens.
		_, err := core.Call(core.Socket(), core.Request{Op: "watch"}, 0, in.show)
		in.hide() // the service went away, so the camera is closed
		log.Print(err)
		time.Sleep(3 * time.Second)
	}
}
