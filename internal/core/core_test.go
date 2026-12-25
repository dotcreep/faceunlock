package core

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"
)

func TestStore(t *testing.T) {
	dir := t.TempDir()
	key := bytes.Repeat([]byte{7}, 32)
	s, err := NewStore(dir, key)
	if err != nil {
		t.Fatal(err)
	}
	want := []Face{{ID: "a", Name: "secretname", Added: time.Now(), Shots: [][]float32{{1, 2, 3}}}}
	if err := s.Save(1000, want); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(s.path(1000))
	if bytes.Contains(raw, []byte("secretname")) {
		t.Fatal("file is readable")
	}
	got, err := s.Load(1000)
	if err != nil || len(got) != 1 || got[0].Name != "secretname" || got[0].Shots[0][2] != 3 {
		t.Fatal(got, err)
	}
	other, _ := NewStore(dir, bytes.Repeat([]byte{8}, 32))
	if _, err := other.Load(1000); err == nil {
		t.Fatal("opened with another key")
	}
	os.WriteFile(s.path(1001), raw, 0o600)
	if _, err := s.Load(1001); err == nil {
		t.Fatal("another user's file was accepted")
	}
	if err := s.Save(1000, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.path(1000)); !os.IsNotExist(err) {
		t.Fatal("file not removed")
	}
}

func TestPam(t *testing.T) {
	in := "#%PAM-1.0\n-auth  optional  x.so\nauth include system-auth\naccount include system-auth\n"
	line := PamLine("sudo")
	out, ok := PamAdd(in, line)
	if !ok || strings.Index(out, line) > strings.Index(out, "x.so") {
		t.Fatal(out)
	}
	if again, _ := PamAdd(out, line); again != out {
		t.Fatal("added twice")
	}
	if PamRemove(out) != in {
		t.Fatalf("not restored: %q", PamRemove(out))
	}
	if changed, _ := PamAdd(out, PamLine("gdm-password")); strings.Contains(changed, "pam_exec") {
		t.Fatal("old line not replaced", changed)
	}
	if _, ok := PamAdd("account include x\n", line); ok {
		t.Fatal("no auth rule")
	}
	copied, ok := PamCopy("/usr/lib/pam.d/gdm-password", in, "gdm-password")
	if !ok || !strings.HasPrefix(copied, CopiedTag) || !strings.Contains(copied, "pam_faceunlock.so") {
		t.Fatal(copied)
	}
}

func TestSecret(t *testing.T) {
	dir := t.TempDir()
	s, _ := NewStore(dir, bytes.Repeat([]byte{7}, 32))
	if err := s.SaveSecret(1000, []byte("hunter2")); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(s.secretPath(1000))
	got, err := s.Secret(1000)
	if err != nil || string(got) != "hunter2" || bytes.Contains(raw, []byte("hunter2")) {
		t.Fatal(string(got), err)
	}
	os.WriteFile(s.secretPath(1001), raw, 0o600)
	if _, err := s.Secret(1001); err == nil {
		t.Fatal("another user's password was accepted")
	}
	s.SaveSecret(1000, nil)
	if got, err := s.Secret(1000); got != nil || err != nil {
		t.Fatal("not removed")
	}
}

func TestBlink(t *testing.T) {
	// An open eye has a dark spot; a closed lid is a horizontal edge.
	face := func(open bool) []byte {
		img := bytes.Repeat([]byte{180}, CropSize*CropSize)
		for _, cx := range eyeX {
			for y := eyeY - eyeHalfH; y < eyeY+eyeHalfH; y++ {
				for x := cx - eyeHalfW; x < cx+eyeHalfW; x++ {
					dark := open && (x-cx)*(x-cx)+(y-eyeY)*(y-eyeY) < 12
					if dark || (!open && y > eyeY+1) {
						img[y*CropSize+x] = 40
					}
				}
			}
		}
		return img
	}
	var b Blink
	for i, step := range []struct{ open, blinked bool }{{true, false}, {true, false}, {false, false}, {true, true}, {true, false}} {
		if b.Add(face(step.open)) != step.blinked {
			t.Fatal("step", i)
		}
	}
	b.Reset()
	b.Add(face(true))
	for range maxShut + 1 {
		b.Add(face(false))
	}
	if b.Add(face(true)) {
		t.Fatal("a long closure is not a blink")
	}
}

func TestPlace(t *testing.T) {
	desk := Session{UID: 1000, Graphical: true, Active: true}
	locked := desk
	locked.Locked = true
	greeter := Session{UID: 42, Graphical: true, Active: true, Greets: true}
	cases := []struct {
		name   string
		a      Ask
		place  string
		refuse bool
	}{
		{"lock screen", Ask{Service: "gdm-password", UID: 1000, Sessions: []Session{locked}}, "lock", false},
		{"after boot", Ask{Service: "gdm-password", UID: 1000, Sessions: []Session{greeter}}, "login", false},
		{"sudo", Ask{Service: "sudo", UID: 1000, Sessions: []Session{desk}}, "sudo", false},
		{"sudo while locked", Ask{Service: "sudo", UID: 1000, Sessions: []Session{locked}}, "sudo", true},
		{"sudo over ssh", Ask{Service: "sudo", UID: 1000, Sessions: []Session{desk}, Caller: &Session{Remote: true}}, "sudo", true},
		{"remote host", Ask{Service: "gdm-password", UID: 1000, RHost: "10.0.0.2"}, "login", true},
		{"lid closed", Ask{Service: "polkit-1", UID: 1000, Sessions: []Session{desk}, LidClosed: true}, "polkit", true},
		{"other service", Ask{Service: "sshd", UID: 1000}, "", true},
	}
	for _, c := range cases {
		place, refuse := Place(c.a)
		if place != c.place || (refuse != "") != c.refuse {
			t.Errorf("%s: got %q %q", c.name, place, refuse)
		}
	}
}

func TestMatchAndSwitches(t *testing.T) {
	faces := []Face{{Shots: [][]float32{{1, 0}, {0, 1}}}}
	if Best(faces, []float32{0, 2}) < 0.999 || Best(faces, []float32{-1, -1}) != 0 {
		t.Fatal("match")
	}
	var c Config
	if c.Set("all", true) != nil || !c.Enabled("login") || c.Set("ssh", true) == nil || c.Enabled("") {
		t.Fatal("switches")
	}
}
