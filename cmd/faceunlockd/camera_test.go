package main

import (
	"bytes"
	"os"
	"testing"
	"time"

	"faceunlock/internal/core"
	"faceunlock/internal/vision"
)

// Run with FACEUNLOCK_CAMERA=1 while sitting in front of the laptop. The face
// is stored encrypted in a temporary folder that the test removes.
func TestAddThenRecognise(t *testing.T) {
	if os.Getenv("FACEUNLOCK_CAMERA") == "" {
		t.Skip("needs the camera and a face")
	}
	dir := t.TempDir()
	s := &server{stateDir: dir, fails: map[uint32][]time.Time{}}
	var err error
	if s.store, err = core.NewStore(dir, bytes.Repeat([]byte{1}, 32)); err != nil {
		t.Fatal(err)
	}
	if s.engine, err = vision.NewEngine("../../models"); err != nil {
		t.Fatal(err)
	}
	uid := uint32(os.Getuid())
	frames := 0
	ev, err := s.enroll(uid, "test", func(e core.Event) error {
		if len(e.Frame) > 0 {
			frames++
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	a := s.recognise(uid, "test", core.Config{Threshold: core.DefaultThreshold}, nil)
	t.Logf("add: %s (%d preview frames); look: ok=%t score=%.2f in %d ms %s", ev.Msg, frames, a.OK, a.Score, a.Millis, a.Reason)
	if !a.OK {
		t.Fatal("own face not recognised")
	}
}
