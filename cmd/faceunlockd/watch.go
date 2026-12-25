package main

import (
	"io"
	"net"
	"time"

	"faceunlock/internal/core"
)

const maxWatchers = 32

// begin tells the watchers of uid that the camera is on. The returned function
// says it is off again. The caller holds s.camera.
func (s *server) begin(uid uint32, place string) func(ok bool) {
	s.publish(uid, core.Event{Busy: true, Place: place})
	return func(ok bool) { s.publish(uid, core.Event{Place: place, OK: ok}) }
}

func (s *server) publish(uid uint32, ev core.Event) {
	s.watch.Lock()
	defer s.watch.Unlock()
	s.busyUID, s.busy = uid, ev
	for ch, who := range s.watchers {
		if who == uid {
			select {
			case ch <- ev:
			default: // a stuck watcher must not stop the camera
			}
		}
	}
}

// follow streams camera use to one user until they disconnect. Users only see
// their own.
func (s *server) follow(c *net.UnixConn, p peer, send func(core.Event) error) {
	ch := make(chan core.Event, 8)
	s.watch.Lock()
	if len(s.watchers) >= maxWatchers {
		s.watch.Unlock()
		return
	}
	if s.watchers == nil {
		s.watchers = map[chan core.Event]uint32{}
	}
	s.watchers[ch] = p.uid
	if s.busy.Busy && s.busyUID == p.uid {
		ch <- s.busy
	}
	s.watch.Unlock()
	defer func() {
		s.watch.Lock()
		delete(s.watchers, ch)
		s.watch.Unlock()
	}()

	gone := make(chan struct{})
	c.SetReadDeadline(time.Time{})
	go func() {
		io.Copy(io.Discard, c)
		close(gone)
	}()
	for {
		select {
		case <-gone:
			return
		case ev := <-ch:
			if send(ev) != nil {
				return
			}
		}
	}
}
