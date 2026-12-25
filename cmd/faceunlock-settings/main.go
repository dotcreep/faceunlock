// Command faceunlock-settings is the settings window.
package main

import (
	"fmt"
	"os"

	"faceunlock/internal/core"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

type window struct {
	*adw.ApplicationWindow
	toasts  *adw.ToastOverlay
	page    *adw.PreferencesPage
	groups  []*adw.PreferencesGroup
	preview *gtk.Picture
	hint    *gtk.Label
	bar     *gtk.ProgressBar
	busy    bool
}

func main() {
	app := adw.NewApplication("io.github.faceunlock", gio.ApplicationDefaultFlags)
	app.ConnectActivate(func() {
		if w := app.ActiveWindow(); w != nil {
			w.Present()
			return
		}
		newWindow(app)
	})
	os.Exit(app.Run(os.Args))
}

func newWindow(app *adw.Application) {
	w := &window{ApplicationWindow: adw.NewApplicationWindow(&app.Application), toasts: adw.NewToastOverlay(), page: adw.NewPreferencesPage()}
	w.SetTitle("Face Unlock")
	w.SetDefaultSize(560, 760)
	view := adw.NewToolbarView()
	view.AddTopBar(adw.NewHeaderBar())
	w.toasts.SetChild(w.page)
	view.SetContent(w.toasts)
	w.SetContent(view)
	w.refresh()
	w.Present()
}

// call runs a request off the interface thread.
func (w *window) call(req core.Request, each func(core.Event), done func(core.Event, error)) {
	go func() {
		ev, err := core.Call(core.Socket(), req, 0, func(ev core.Event) {
			if each != nil && !ev.Done {
				glib.IdleAdd(func() { each(ev) })
			}
		})
		if err == nil && !ev.OK && ev.Attempt == nil {
			err = fmt.Errorf("%s", ev.Msg)
		}
		glib.IdleAdd(func() { done(ev, err) })
	}()
}

func (w *window) say(text string) {
	t := adw.NewToast(glib.MarkupEscapeText(text))
	w.toasts.AddToast(t)
}

func row(title, subtitle string) *adw.ActionRow {
	r := adw.NewActionRow()
	r.SetUseMarkup(false) // names and errors are text, not markup
	r.SetTitle(title)
	r.SetSubtitle(subtitle)
	return r
}

func button(label string, clicked func()) *gtk.Button {
	b := gtk.NewButtonWithLabel(label)
	b.SetVAlign(gtk.AlignCenter)
	b.ConnectClicked(clicked)
	return b
}

func (w *window) group(title, description string) *adw.PreferencesGroup {
	g := adw.NewPreferencesGroup()
	g.SetTitle(title)
	g.SetDescription(description)
	w.page.Add(g)
	w.groups = append(w.groups, g)
	return g
}

func (w *window) refresh() {
	w.call(core.Request{Op: "status"}, nil, func(ev core.Event, err error) {
		for _, g := range w.groups {
			w.page.Remove(g)
		}
		w.groups = nil
		if ev.Config == nil {
			g := w.group("Not available", "Your password works as usual.")
			r := row("Problem", fmt.Sprint(err))
			r.AddSuffix(button("Try again", w.refresh))
			g.Add(r)
			return
		}
		state := w.group("Status", "")
		if err != nil {
			state.Add(row("Camera not available", err.Error()+". Your password works as usual."))
		} else {
			state.Add(row("Ready", "Infrared camera "+ev.Camera))
		}
		w.light(state, ev.Config.Emitter, ev.Light)
		w.faces(ev.Faces)
		w.places(*ev.Config, len(ev.Faces) > 0)
		w.keyring(ev.Keyring, len(ev.Faces) > 0)
		w.attempts(ev.Attempts)
	})
}

// light is the switch for turning the infrared light on before each look.
func (w *window) light(g *adw.PreferencesGroup, on, supported bool) {
	if !supported {
		g.Add(row("Infrared light", "This camera has no standard control. If the picture stays black, see the README."))
		return
	}
	s := adw.NewSwitchRow()
	s.SetTitle("Turn on the infrared light")
	s.SetSubtitle("Needed by many cameras made for Windows Hello")
	s.SetActive(on)
	s.NotifyProperty("active", func() {
		w.call(core.Request{Op: "set", Place: "emitter", On: s.Active()}, nil, func(_ core.Event, err error) {
			if err != nil {
				w.say(err.Error())
			}
			w.refresh()
		})
	})
	g.Add(s)
}

func (w *window) faces(faces []core.Face) {
	g := w.group("Faces", "Only encrypted numbers are stored. No picture is saved.")
	if len(faces) == 0 {
		g.Add(row("No face yet", "Add one to start."))
	}
	for _, f := range faces {
		r := row(f.Name, "Added "+f.Added.Format("2006-01-02"))
		r.AddSuffix(button("Delete", func() { w.confirmDelete(f) }))
		g.Add(r)
	}
	name := adw.NewEntryRow()
	name.SetTitle("Name, such as With glasses")
	add := func() { w.enroll(name.Text()) }
	name.ConnectEntryActivated(add)
	name.AddSuffix(button("Add face", add))
	g.Add(name)

	w.preview = gtk.NewPicture()
	w.preview.SetSizeRequest(320, 180)
	w.preview.SetVisible(false)
	w.hint = gtk.NewLabel("")
	w.bar = gtk.NewProgressBar()
	w.bar.SetVisible(false)
	box := gtk.NewBox(gtk.OrientationVertical, 8)
	box.SetMarginTop(12)
	box.Append(w.preview)
	box.Append(w.hint)
	box.Append(w.bar)
	g.Add(box)
}

func (w *window) confirmDelete(f core.Face) {
	d := adw.NewAlertDialog("Delete this face?", "")
	d.SetBody(f.Name)
	d.AddResponse("cancel", "Cancel")
	d.AddResponse("delete", "Delete")
	d.SetResponseAppearance("delete", adw.ResponseDestructive)
	d.ConnectResponse(func(response string) {
		if response != "delete" {
			return
		}
		w.call(core.Request{Op: "delete", ID: f.ID}, nil, w.report)
	})
	d.Present(w)
}

func (w *window) report(ev core.Event, err error) {
	if err != nil {
		w.say(err.Error())
	} else if ev.Msg != "" {
		w.say(ev.Msg)
	}
	w.refresh()
}

func (w *window) enroll(name string) {
	if w.busy {
		return
	}
	w.busy = true
	w.hint.SetText("Waiting for permission and camera…")
	w.preview.SetVisible(true)
	w.bar.SetVisible(true)
	w.call(core.Request{Op: "enroll", Name: name}, func(ev core.Event) {
		w.hint.SetText(ev.Msg)
		w.bar.SetFraction(ev.Progress)
		if tex, err := gdk.NewTextureFromBytes(glib.NewBytesWithGo(ev.Frame)); err == nil {
			w.preview.SetPaintable(tex)
		}
	}, func(ev core.Event, err error) {
		w.busy = false
		w.report(ev, err)
	})
}

func (w *window) places(c core.Config, haveFace bool) {
	g := w.group("Use face unlock for", "Your password always works. Changes apply at once, without logout.")
	for _, p := range []struct{ key, title, note string }{
		{"lock", "Lock screen", ""},
		{"sudo", "sudo in the terminal", ""},
		{"polkit", "Admin dialogs", ""},
		{"login", "Sign in after boot", "Save your password below to open the keyring too"},
		{"blink", "Require a sign of life", "A blink, so that a printed photo is not enough"},
		{"motion", "A small head turn also counts", "Easier than blinking on cue"},
	} {
		s := adw.NewSwitchRow()
		s.SetTitle(p.title)
		s.SetSubtitle(p.note)
		on := c.Enabled(p.key) || (p.key == "blink" && c.Blink) || (p.key == "motion" && c.Motion)
		s.SetActive(on)
		// Turning off stays possible without a face.
		s.SetSensitive(haveFace || on)
		s.NotifyProperty("active", func() {
			w.call(core.Request{Op: "set", Place: p.key, On: s.Active()}, nil, func(_ core.Event, err error) {
				if err != nil {
					w.say(err.Error())
				}
				w.refresh()
			})
		})
		g.Add(s)
	}
}

func (w *window) keyring(saved, haveFace bool) {
	g := w.group("Keyring at sign in", "Your login password is saved encrypted, so signing in by face can open the keyring. Anyone with root on this laptop could read it back.")
	if saved {
		r := row("Password saved", "Save it again after you change your password")
		r.AddSuffix(button("Forget", func() { w.call(core.Request{Op: "secret-forget"}, nil, w.report) }))
		g.Add(r)
	}
	entry := adw.NewPasswordEntryRow()
	entry.SetTitle("Login password")
	save := func() {
		if entry.Text() == "" {
			return
		}
		secret := []byte(entry.Text())
		entry.SetText("")
		w.call(core.Request{Op: "secret-set", Secret: secret}, nil, w.report)
	}
	entry.ConnectEntryActivated(save)
	entry.AddSuffix(button("Save", save))
	entry.SetSensitive(haveFace)
	g.Add(entry)
}

func (w *window) attempts(list []core.Attempt) {
	g := w.group("Recent attempts", "")
	test := button("Test recognition", func() {
		w.say("Look at the camera, then blink or turn your head a little")
		w.call(core.Request{Op: "test"}, nil, func(ev core.Event, err error) {
			switch {
			case err != nil:
				w.say(err.Error())
			case ev.OK:
				w.say(fmt.Sprintf("Recognised in %d ms, score %.2f", ev.Attempt.Millis, ev.Attempt.Score))
			default:
				w.say(fmt.Sprintf("Not recognised, score %.2f %s", ev.Attempt.Score, ev.Msg))
			}
			w.refresh()
		})
	})
	g.SetHeaderSuffix(test)
	if len(list) == 0 {
		g.Add(row("Nothing yet", ""))
	}
	for _, a := range list {
		result := "Accepted"
		if !a.OK {
			result = "Password used"
		}
		r := row(a.When.Format("2006-01-02 15:04")+"  "+a.Place, fmt.Sprintf("score %.2f, %d ms %s", a.Score, a.Millis, a.Reason))
		r.AddSuffix(gtk.NewLabel(result))
		g.Add(r)
	}
}
