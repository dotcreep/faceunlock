package core

// Session is what logind knows about one login session.
type Session struct {
	UID                    uint32
	Graphical, Remote      bool
	Active, Locked, Greets bool
}

// Ask is everything that decides whether the camera may be used to sign in.
type Ask struct {
	Service   string // PAM service name
	RHost     string
	UID       uint32
	Caller    *Session // session of the calling process, nil if it has none
	Sessions  []Session
	LidClosed bool
}

// Place turns a PAM service into one of the four switches, or says why the face
// must not be used now.
func Place(a Ask) (place, refuse string) {
	var desktop, inUse bool
	for _, s := range a.Sessions {
		if s.UID == a.UID && s.Graphical && !s.Remote && !s.Greets {
			desktop = true
			inUse = inUse || (s.Active && !s.Locked)
		}
	}
	switch a.Service {
	case "sudo", "sudo-i":
		place = "sudo"
	case "polkit-1":
		place = "polkit"
	case "gdm-password":
		place = "login"
		if desktop {
			place = "lock"
		}
	default:
		return "", "service " + a.Service + " is not supported"
	}
	switch {
	case a.RHost != "":
		return place, "remote request"
	case a.Caller != nil && a.Caller.Remote:
		return place, "remote session"
	case a.LidClosed:
		return place, "lid is closed"
	// Nobody at the desktop can have typed the command if it is locked or away.
	case (place == "sudo" || place == "polkit") && !inUse:
		return place, "no unlocked desktop in front of the camera"
	}
	return place, ""
}
