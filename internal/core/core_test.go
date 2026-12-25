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
	out, ok := PamAdd(in)
	if !ok || strings.Index(out, PamLine) > strings.Index(out, "x.so") {
		t.Fatal(out)
	}
	if again, _ := PamAdd(out); again != out {
		t.Fatal("added twice")
	}
	if PamRemove(out) != in {
		t.Fatalf("not restored: %q", PamRemove(out))
	}
	old := strings.Replace(out, " stdout", "", 1)
	if upgraded, _ := PamAdd(old); upgraded != out {
		t.Fatal("old line not replaced", upgraded)
	}
	if _, ok := PamAdd("account include x\n"); ok {
		t.Fatal("no auth rule")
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
