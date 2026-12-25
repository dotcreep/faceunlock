// Package core holds what the service, the command and the settings app share.
package core

import (
	"encoding/json"
	"errors"
	"io"
	"math"
	"net"
	"os"
	"time"
)

const DefaultSocket = "/run/faceunlock/sock"

// Socket is the service address. FACEUNLOCK_SOCK is for development; the
// sign-in helper never reads it.
func Socket() string {
	if s := os.Getenv("FACEUNLOCK_SOCK"); s != "" {
		return s
	}
	return DefaultSocket
}

type Config struct {
	Lock      bool    `json:"lock"`
	Sudo      bool    `json:"sudo"`
	Polkit    bool    `json:"polkit"`
	Login     bool    `json:"login"`
	Threshold float64 `json:"threshold"`
	Blink     bool    `json:"blink"`   // sign in only after a sign of life
	Motion    bool    `json:"motion"`  // a small head turn counts too, not only a blink
	Emitter   bool    `json:"emitter"` // turn the infrared light on before looking
}

// DefaultConfig has every place off, and the blink check and light setup on.
func DefaultConfig() Config {
	return Config{Threshold: DefaultThreshold, Blink: true, Motion: true, Emitter: true}
}

// The lowest threshold is the one OpenCV documents for SFace.
const MinThreshold, MaxThreshold = 0.363, 0.95

// DefaultThreshold is stricter than the 0.363 OpenCV documents for SFace on
// colour photos, because it has not been tuned for infrared.
const DefaultThreshold = 0.5

// Set switches one place, the blink check or the light setup on or off. "all" means every place.
func (c *Config) Set(place string, on bool) error {
	switch place {
	case "lock":
		c.Lock = on
	case "sudo":
		c.Sudo = on
	case "polkit":
		c.Polkit = on
	case "login":
		c.Login = on
	case "blink":
		c.Blink = on
	case "motion":
		c.Motion = on
	case "emitter":
		c.Emitter = on
	case "all":
		c.Lock, c.Sudo, c.Polkit, c.Login = on, on, on, on
	default:
		return errors.New("unknown place " + place + ": use lock, sudo, polkit, login, blink, motion, emitter or all")
	}
	return nil
}

func (c Config) Enabled(place string) bool {
	switch place {
	case "lock":
		return c.Lock
	case "sudo":
		return c.Sudo
	case "polkit":
		return c.Polkit
	case "login":
		return c.Login
	}
	return false
}

type Face struct {
	ID    string      `json:"id"`
	Name  string      `json:"name"`
	Added time.Time   `json:"added"`
	Shots [][]float32 `json:"shots,omitempty"`
}

type Attempt struct {
	When   time.Time `json:"when"`
	User   string    `json:"user"`
	Place  string    `json:"place"`
	OK     bool      `json:"ok"`
	Score  float64   `json:"score"`
	Millis int64     `json:"ms"`
	Reason string    `json:"reason,omitempty"`
}

type Request struct {
	// status, auth, test, measure, enroll, delete, set, threshold, watch,
	// secret-set, secret-forget
	Op      string  `json:"op"`
	Value   float64 `json:"value,omitempty"`  // threshold
	Secret  []byte  `json:"secret,omitempty"` // login password, for the keyring
	Want    bool    `json:"want,omitempty"`   // auth: the caller can use a saved password
	User    string  `json:"user,omitempty"`
	Service string  `json:"service,omitempty"`
	RHost   string  `json:"rhost,omitempty"`
	Name    string  `json:"name,omitempty"`
	ID      string  `json:"id,omitempty"`
	Place   string  `json:"place,omitempty"`
	On      bool    `json:"on,omitempty"`
}

type Event struct {
	Msg      string    `json:"msg,omitempty"`
	Progress float64   `json:"progress,omitempty"`
	Frame    []byte    `json:"frame,omitempty"` // JPEG preview
	Done     bool      `json:"done,omitempty"`
	OK       bool      `json:"ok,omitempty"`
	Camera   string    `json:"camera,omitempty"`
	Config   *Config   `json:"config,omitempty"`
	Faces    []Face    `json:"faces,omitempty"`
	Attempts []Attempt `json:"attempts,omitempty"`
	Attempt  *Attempt  `json:"attempt,omitempty"`
	Scores   []float64 `json:"scores,omitempty"`  // measure
	Secret   []byte    `json:"secret,omitempty"`  // only ever sent to root
	Keyring  bool      `json:"keyring,omitempty"` // status: a password is saved
	Light    bool      `json:"light,omitempty"`   // status: the service can turn the infrared light on
	Busy     bool      `json:"busy,omitempty"`    // watch: the camera is on
	Place    string    `json:"place,omitempty"`   // watch: what it is used for
}

// Call sends one request and passes every event to each. It returns the last
// event. timeout 0 means no limit.
func Call(socket string, req Request, timeout time.Duration, each func(Event)) (Event, error) {
	var last Event
	conn, err := net.DialTimeout("unix", socket, time.Second)
	if err != nil {
		return last, errors.New("face unlock service is not running")
	}
	defer conn.Close()
	if timeout > 0 {
		conn.SetDeadline(time.Now().Add(timeout))
	}
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return last, err
	}
	dec := json.NewDecoder(conn)
	for {
		var ev Event
		if err := dec.Decode(&ev); err != nil {
			if err == io.EOF {
				err = errors.New("service closed the connection")
			}
			return last, err
		}
		if each != nil {
			each(ev)
		}
		if ev.Done {
			return ev, nil
		}
	}
}

// Cosine is the similarity of two face vectors, 1 for the same direction.
func Cosine(a, b []float32) float64 {
	if len(a) != len(b) || len(a) == 0 {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / math.Sqrt(na*nb)
}

// Best is the highest similarity between v and any stored shot.
func Best(faces []Face, v []float32) float64 {
	best := 0.0
	for _, f := range faces {
		for _, s := range f.Shots {
			best = math.Max(best, Cosine(s, v))
		}
	}
	return best
}
