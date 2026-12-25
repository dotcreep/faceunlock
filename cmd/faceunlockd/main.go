// Command faceunlockd owns the infrared camera and the encrypted face data.
package main

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"faceunlock/internal/core"
	"faceunlock/internal/vision"

	"golang.org/x/sys/unix"
)

const (
	authTime    = 4 * time.Second
	blinkTime   = 7 * time.Second // time to notice the message and blink
	measureTime = 6 * time.Second
	// A half-closed eye scores a little lower than an open one.
	blinkMargin = 0.15
	noLife      = "no blink or head turn seen"
	enrollTime  = 60 * time.Second
	shotsWanted = 12
	maxFaces    = 5
)

type server struct {
	stateDir string
	store    *core.Store
	engine   *vision.Engine

	camera sync.Mutex // one user of the camera and the models at a time
	data   sync.Mutex // config, attempts, face files, failures
	fails  map[uint32][]time.Time

	watch    sync.Mutex // watchers and what the camera is doing
	watchers map[chan core.Event]uint32
	busyUID  uint32
	busy     core.Event
}

type peer struct {
	uid uint32
	pid int32
}

func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func main() {
	log.SetFlags(0)
	creds := os.Getenv("CREDENTIALS_DIRECTORY")
	if creds == "" {
		log.Fatal("no key: start this through systemd (CREDENTIALS_DIRECTORY is empty)")
	}
	key, err := os.ReadFile(filepath.Join(creds, "faceunlock.key"))
	if err != nil {
		log.Fatal(err)
	}
	s := &server{stateDir: env("STATE_DIRECTORY", "/var/lib/faceunlock"), fails: map[uint32][]time.Time{}}
	if s.store, err = core.NewStore(s.stateDir, key); err != nil {
		log.Fatal(err)
	}
	if s.engine, err = vision.NewEngine(env("FACEUNLOCK_MODELS", "/usr/local/share/faceunlock")); err != nil {
		log.Fatal(err)
	}
	socket := core.Socket()
	os.Remove(socket)
	l, err := net.Listen("unix", socket)
	if err != nil {
		log.Fatal(err)
	}
	// Anyone may connect; each request is checked against the caller's uid.
	if err := os.Chmod(socket, 0o666); err != nil {
		log.Fatal(err)
	}
	log.Print("listening on ", socket)
	ready()
	for {
		c, err := l.Accept()
		if err != nil {
			log.Fatal(err)
		}
		go s.serve(c.(*net.UnixConn))
	}
}

// ready tells systemd that requests are answered now, so "restart" waits while
// the models load.
func ready() {
	addr := os.Getenv("NOTIFY_SOCKET")
	if addr == "" {
		return
	}
	c, err := net.Dial("unixgram", addr)
	if err == nil {
		_, err = c.Write([]byte("READY=1"))
		c.Close()
	}
	if err != nil {
		log.Print("notify: ", err)
	}
}

func peerOf(c *net.UnixConn) (peer, error) {
	raw, err := c.SyscallConn()
	if err != nil {
		return peer{}, err
	}
	var cred *unix.Ucred
	var credErr error
	err = raw.Control(func(fd uintptr) {
		cred, credErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	})
	if err = errors.Join(err, credErr); err != nil {
		return peer{}, err
	}
	return peer{cred.Uid, cred.Pid}, nil
}

func (s *server) serve(c *net.UnixConn) {
	defer c.Close()
	p, err := peerOf(c)
	if err != nil {
		return
	}
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	var req core.Request
	if json.NewDecoder(&limited{c, 4096}).Decode(&req) != nil {
		return
	}
	enc := json.NewEncoder(c)
	send := func(ev core.Event) error {
		c.SetWriteDeadline(time.Now().Add(5 * time.Second))
		return enc.Encode(ev)
	}
	if req.Op == "watch" {
		s.follow(c, p, send)
		return
	}
	ev, err := s.handle(p, req, send)
	ev.Done = true
	if err != nil {
		ev.OK, ev.Msg = false, err.Error()
	}
	send(ev)
}

type limited struct {
	c net.Conn
	n int
}

func (l *limited) Read(b []byte) (int, error) {
	if l.n <= 0 {
		return 0, errors.New("request too large")
	}
	n, err := l.c.Read(b[:min(len(b), l.n)])
	l.n -= n
	return n, err
}

func lookup(name string, p peer) (uint32, error) {
	uid := p.uid
	if name != "" {
		u, err := user.Lookup(name)
		if err != nil {
			return 0, errors.New("unknown user")
		}
		n, err := strconv.ParseUint(u.Uid, 10, 32)
		if err != nil {
			return 0, err
		}
		uid = uint32(n)
	}
	if p.uid != 0 && p.uid != uid {
		return 0, errors.New("not allowed for another user")
	}
	return uid, nil
}

func (s *server) handle(p peer, req core.Request, send func(core.Event) error) (core.Event, error) {
	uid, err := lookup(req.User, p)
	if err != nil {
		return core.Event{}, err
	}
	switch req.Op {
	case "status":
		return s.status(uid)
	case "auth":
		return s.auth(p, uid, req, send)
	case "test":
		cfg := s.config()
		a := s.recognise(uid, "test", cfg, nil)
		s.record(a)
		return core.Event{OK: a.OK, Msg: a.Reason, Attempt: &a}, nil
	case "measure":
		return s.measure(uid)
	case "threshold":
		if err := authorize(p, "io.github.faceunlock.settings"); err != nil {
			return core.Event{}, err
		}
		return s.threshold(req.Value)
	case "secret-set", "secret-forget":
		if err := authorize(p, "io.github.faceunlock.faces"); err != nil {
			return core.Event{}, err
		}
		return s.secret(uid, req)
	case "enroll":
		if err := authorize(p, "io.github.faceunlock.faces"); err != nil {
			return core.Event{}, err
		}
		return s.enroll(uid, req.Name, send)
	case "delete":
		if err := authorize(p, "io.github.faceunlock.faces"); err != nil {
			return core.Event{}, err
		}
		return s.delete(uid, req.ID)
	case "set":
		if err := authorize(p, "io.github.faceunlock.settings"); err != nil {
			return core.Event{}, err
		}
		return s.set(req.Place, req.On)
	}
	return core.Event{}, errors.New("unknown request")
}

func (s *server) config() core.Config {
	s.data.Lock()
	defer s.data.Unlock()
	c := core.DefaultConfig()
	if b, err := os.ReadFile(filepath.Join(s.stateDir, "config.json")); err == nil {
		if json.Unmarshal(b, &c) != nil {
			return core.DefaultConfig() // broken file: all off
		}
	}
	if c.Threshold < core.MinThreshold || c.Threshold > core.MaxThreshold {
		c.Threshold = core.DefaultThreshold
	}
	return c
}

func (s *server) set(place string, on bool) (core.Event, error) {
	c := s.config()
	if err := c.Set(place, on); err != nil {
		return core.Event{}, err
	}
	return s.saveConfig(c)
}

func (s *server) threshold(v float64) (core.Event, error) {
	if v < core.MinThreshold || v > core.MaxThreshold {
		return core.Event{}, fmt.Errorf("threshold must be between %.3f and %.2f", core.MinThreshold, core.MaxThreshold)
	}
	c := s.config()
	c.Threshold = v
	return s.saveConfig(c)
}

func (s *server) saveConfig(c core.Config) (core.Event, error) {
	b, err := json.Marshal(c)
	if err != nil {
		return core.Event{}, err
	}
	s.data.Lock()
	defer s.data.Unlock()
	return core.Event{OK: true, Config: &c}, core.WriteFile(filepath.Join(s.stateDir, "config.json"), b, 0o600)
}

func (s *server) attempts() []core.Attempt {
	var all []core.Attempt
	if b, err := os.ReadFile(filepath.Join(s.stateDir, "attempts.json")); err == nil {
		json.Unmarshal(b, &all)
	}
	return all
}

func (s *server) record(a core.Attempt) {
	s.data.Lock()
	defer s.data.Unlock()
	all := append([]core.Attempt{a}, s.attempts()...)
	b, err := json.Marshal(all[:min(len(all), 50)])
	if err == nil {
		err = core.WriteFile(filepath.Join(s.stateDir, "attempts.json"), b, 0o600)
	}
	if err != nil {
		log.Print(err)
	}
}

func (s *server) faces(uid uint32) ([]core.Face, error) {
	s.data.Lock()
	defer s.data.Unlock()
	return s.store.Load(uid)
}

func (s *server) status(uid uint32) (core.Event, error) {
	faces, err := s.faces(uid)
	if err != nil {
		return core.Event{}, err
	}
	for i := range faces {
		faces[i].Shots = nil // vectors never leave the service
	}
	c := s.config()
	ev := core.Event{OK: true, Config: &c, Faces: faces}
	if n, err := vision.FindIR(); err != nil {
		ev.OK, ev.Msg = false, err.Error()
	} else {
		ev.Camera = fmt.Sprintf("/dev/video%d", n)
		ev.Light = vision.HasEmitter(n)
	}
	name := ""
	if u, err := user.LookupId(strconv.Itoa(int(uid))); err == nil {
		name = u.Username
	}
	s.data.Lock()
	defer s.data.Unlock()
	if secret, err := s.store.Secret(uid); err == nil && secret != nil {
		ev.Keyring = true
		clear(secret)
	}
	for _, a := range s.attempts() {
		if a.User == name && len(ev.Attempts) < 10 {
			ev.Attempts = append(ev.Attempts, a)
		}
	}
	return ev, nil
}

// blocked allows three failed looks a minute, then only the password.
func (s *server) blocked(uid uint32) bool {
	s.data.Lock()
	defer s.data.Unlock()
	var recent []time.Time
	for _, t := range s.fails[uid] {
		if time.Since(t) < time.Minute {
			recent = append(recent, t)
		}
	}
	s.fails[uid] = recent
	return len(recent) >= 3
}

func (s *server) auth(p peer, uid uint32, req core.Request, send func(core.Event) error) (core.Event, error) {
	ask, err := gather(p.pid, req.Service, req.RHost, uid)
	if err != nil {
		return core.Event{}, err
	}
	place, refuse := core.Place(ask)
	cfg := s.config()
	switch {
	case refuse != "":
		return core.Event{}, errors.New(refuse)
	case !cfg.Enabled(place):
		return core.Event{}, errors.New("face unlock is off for " + place)
	case s.blocked(uid):
		return core.Event{}, errors.New("too many failed looks, use the password")
	}
	looking := "looking"
	switch {
	case cfg.Blink && cfg.Motion:
		looking = "looking-move"
	case cfg.Blink:
		looking = "looking-blink"
	}
	a := s.recognise(uid, place, cfg, func() { send(core.Event{Msg: looking}) })
	if !a.OK && (a.Reason == "" || a.Reason == noLife) {
		s.data.Lock()
		s.fails[uid] = append(s.fails[uid], time.Now())
		s.data.Unlock()
	}
	s.record(a)
	ev := core.Event{OK: a.OK, Msg: a.Reason, Attempt: &a}
	// The password leaves the service only for root, and only to sign in after
	// boot, when the keyring is still shut.
	if a.OK && req.Want && p.uid == 0 && place == "login" {
		s.data.Lock()
		defer s.data.Unlock()
		if ev.Secret, err = s.store.Secret(uid); err != nil {
			log.Print(err)
		}
	}
	return ev, nil
}

func (s *server) secret(uid uint32, req core.Request) (core.Event, error) {
	s.data.Lock()
	defer s.data.Unlock()
	if req.Op == "secret-forget" {
		return core.Event{OK: true, Msg: "Saved password removed"}, s.store.SaveSecret(uid, nil)
	}
	if len(req.Secret) == 0 || len(req.Secret) > 512 {
		return core.Event{}, errors.New("password must have 1 to 512 bytes")
	}
	faces, err := s.store.Load(uid)
	if err != nil {
		return core.Event{}, err
	}
	if len(faces) == 0 {
		return core.Event{}, errors.New("add a face first")
	}
	defer clear(req.Secret)
	return core.Event{OK: true, Msg: "Password saved, encrypted"}, s.store.SaveSecret(uid, req.Secret)
}

// measure reports how alike whoever sits in front is to the saved faces, to
// choose a threshold. It signs nobody in.
func (s *server) measure(uid uint32) (core.Event, error) {
	faces, err := s.faces(uid)
	if err != nil {
		return core.Event{}, err
	}
	if len(faces) == 0 {
		return core.Event{}, errors.New("no face added yet")
	}
	if !s.camera.TryLock() {
		return core.Event{}, errors.New("camera is busy")
	}
	defer s.camera.Unlock()
	cam, err := openIR(s.config().Emitter)
	if err != nil {
		return core.Event{}, err
	}
	defer cam.Close()
	end := s.begin(uid, "test")
	defer end(true)
	ev := core.Event{OK: true}
	for start := time.Now(); time.Since(start) < measureTime; {
		f, err := s.engine.Next(cam, false)
		if err != nil {
			return core.Event{}, err
		}
		if f.Shot != nil {
			ev.Scores = append(ev.Scores, core.Best(faces, f.Shot))
		}
	}
	c := s.config()
	ev.Config = &c
	return ev, nil
}

// recognise needs two matching frames and, unless that check is off, a sign of
// life: a blink, or if allowed a turn of the head. Reason stays empty for a plain
// mismatch.
func (s *server) recognise(uid uint32, place string, cfg core.Config, started func()) (a core.Attempt) {
	start := time.Now()
	a = core.Attempt{When: start, Place: place}
	if u, err := user.LookupId(strconv.Itoa(int(uid))); err == nil {
		a.User = u.Username
	}
	defer func() { a.Millis = time.Since(start).Milliseconds() }()

	faces, err := s.faces(uid)
	if err == nil && len(faces) == 0 {
		err = errors.New("no face added yet")
	}
	if err != nil {
		a.Reason = err.Error()
		return
	}
	if !s.camera.TryLock() {
		a.Reason = "camera is busy"
		return
	}
	defer s.camera.Unlock()
	cam, err := openIR(cfg.Emitter)
	if err != nil {
		a.Reason = err.Error()
		return
	}
	defer cam.Close()
	end := s.begin(uid, place)
	defer func() { end(a.OK) }()
	if started != nil {
		started()
	}
	limit := authTime
	if cfg.Blink {
		limit = blinkTime
	}
	var blink core.Blink
	var turn core.Turn
	matches, matched, alive := 0, false, !cfg.Blink
	for time.Since(start) < limit {
		f, err := s.engine.Next(cam, false)
		if err != nil {
			a.Reason = err.Error()
			return
		}
		if f.Shot == nil {
			matches = 0
			blink.Reset()
			turn.Reset()
			continue
		}
		score := core.Best(faces, f.Shot)
		a.Score = max(a.Score, score)
		// It must be the same face that moves, not someone beside a photo.
		if score < cfg.Threshold-blinkMargin {
			matched, alive = false, !cfg.Blink
			blink.Reset()
			turn.Reset()
		} else if cfg.Blink {
			// Both see every frame, so neither loses its place.
			blinked := blink.Add(f.Crop)
			turned := cfg.Motion && turn.Add(f.Marks)
			alive = alive || blinked || turned
		}
		if score < cfg.Threshold {
			matches = 0
		} else if matches++; matches == 2 {
			matched = true
		}
		if matched && alive {
			a.OK = true
			return
		}
	}
	if matched {
		a.Reason = noLife
	}
	return
}

// openIR turns the light on first when asked: the camera forgets the setting
// after power loss, so this is done on every look.
func openIR(light bool) (*vision.Camera, error) {
	n, err := vision.FindIR()
	if err != nil {
		return nil, err
	}
	if light {
		if err := vision.EnableEmitter(n); err != nil && !errors.Is(err, vision.ErrNoEmitter) {
			log.Print("infrared light: ", err) // the picture may still be lit
		}
	}
	return vision.OpenCamera(n)
}

var poses = []string{"Look straight at the camera", "Turn a little to the left", "Turn a little to the right"}

func (s *server) enroll(uid uint32, name string, send func(core.Event) error) (result core.Event, _ error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 60 {
		return core.Event{}, errors.New("give this face a name of up to 60 characters")
	}
	faces, err := s.faces(uid)
	if err != nil {
		return core.Event{}, err
	}
	if len(faces) >= maxFaces {
		return core.Event{}, fmt.Errorf("at most %d faces: delete one first", maxFaces)
	}
	if !s.camera.TryLock() {
		return core.Event{}, errors.New("camera is busy")
	}
	defer s.camera.Unlock()
	cam, err := openIR(s.config().Emitter)
	if err != nil {
		return core.Event{}, err
	}
	defer cam.Close()
	end := s.begin(uid, "enroll")
	defer func() { end(result.OK) }()

	face := core.Face{ID: rand.Text()[:8], Name: name, Added: time.Now()}
	var last time.Time
	for start := time.Now(); len(face.Shots) < shotsWanted; {
		if time.Since(start) > enrollTime {
			return core.Event{}, errors.New("no clear face seen in time: move closer and try again")
		}
		f, err := s.engine.Next(cam, true)
		if err != nil {
			return core.Event{}, err
		}
		if f.Shot != nil && time.Since(last) > 350*time.Millisecond {
			// A second person stepping in must not become part of this face.
			if len(face.Shots) == 0 || core.Cosine(face.Shots[0], f.Shot) > 0.3 {
				face.Shots = append(face.Shots, f.Shot)
				last = time.Now()
			}
		}
		pose := min(len(face.Shots)*len(poses)/shotsWanted, len(poses)-1)
		if err := send(core.Event{Msg: poses[pose], Progress: float64(len(face.Shots)) / shotsWanted, Frame: f.JPEG}); err != nil {
			return core.Event{}, errors.New("cancelled")
		}
	}
	s.data.Lock()
	defer s.data.Unlock()
	faces, err = s.store.Load(uid)
	if err != nil {
		return core.Event{}, err
	}
	if err := s.store.Save(uid, append(faces, face)); err != nil {
		return core.Event{}, err
	}
	return core.Event{OK: true, Msg: "Face saved, encrypted", Progress: 1}, nil
}

func (s *server) delete(uid uint32, id string) (core.Event, error) {
	s.data.Lock()
	defer s.data.Unlock()
	faces, err := s.store.Load(uid)
	if err != nil {
		return core.Event{}, err
	}
	for i, f := range faces {
		if f.ID == id {
			rest := append(faces[:i], faces[i+1:]...)
			if len(rest) == 0 {
				if err := s.store.SaveSecret(uid, nil); err != nil {
					return core.Event{}, err
				}
			}
			return core.Event{OK: true, Msg: "Face deleted"}, s.store.Save(uid, rest)
		}
	}
	return core.Event{}, errors.New("no face with that id")
}
