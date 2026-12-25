package main

import (
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"faceunlock/internal/core"
)

func TestWatch(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	s := &server{}
	go func() {
		c, err := l.Accept()
		if err == nil {
			s.serve(c.(*net.UnixConn))
		}
	}()
	got := make(chan core.Event, 4)
	go core.Call(sock, core.Request{Op: "watch"}, 5*time.Second, func(e core.Event) { got <- e })
	for i := 0; ; i++ {
		s.watch.Lock()
		n := len(s.watchers)
		s.watch.Unlock()
		if n == 1 {
			break
		}
		if i > 200 {
			t.Fatal("watcher not registered")
		}
		time.Sleep(10 * time.Millisecond)
	}
	me := uint32(os.Getuid())
	s.begin(me+1, "sudo")(true) // another user: not for us
	s.begin(me, "lock")(true)
	for _, want := range []core.Event{{Busy: true, Place: "lock"}, {Place: "lock", OK: true}} {
		select {
		case e := <-got:
			if e.Busy != want.Busy || e.Place != want.Place || e.OK != want.OK {
				t.Fatalf("got %+v, want %+v", e, want)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("no event")
		}
	}
}
