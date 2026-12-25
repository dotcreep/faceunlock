package core

import "strings"

const (
	pamMark = "# faceunlock"
	// CopiedTag heads a copy in /etc/pam.d of a file from /usr/lib/pam.d.
	CopiedTag = "# faceunlock-copy of "
)

// Both lines make the face check enough on its own, and ignored when it fails,
// so the password flow below stays as it was.
const (
	execLine = "auth       sufficient   pam_exec.so quiet stdout /usr/local/libexec/faceunlock/faceunlock pam " + pamMark
	// GDM needs a module of its own: only a module can hand the saved password
	// on, so the keyring opens.
	gdmLine = "auth       sufficient   /usr/local/libexec/faceunlock/pam_faceunlock.so " + pamMark
)

// PamLine is the line for one PAM service.
func PamLine(service string) string {
	if service == "gdm-password" {
		return gdmLine
	}
	return execLine
}

// PamAdd puts line before the first auth rule. It reports false when there is no
// auth rule, and leaves a file that already has the line unchanged.
func PamAdd(text, line string) (string, bool) {
	if strings.Contains(text, line) {
		return text, true
	}
	lines := strings.Split(PamRemove(text), "\n")
	for i, l := range lines {
		f := strings.Fields(l)
		if len(f) > 0 && strings.TrimPrefix(f[0], "-") == "auth" {
			out := append([]string{}, lines[:i]...)
			out = append(out, line)
			return strings.Join(append(out, lines[i:]...), "\n"), true
		}
	}
	return text, false
}

// PamRemove drops every line this program added.
func PamRemove(text string) string {
	var out []string
	for _, l := range strings.Split(text, "\n") {
		if !strings.HasSuffix(l, pamMark) {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

// PamCopy builds the /etc copy of a vendor file.
func PamCopy(vendorPath, vendorText, service string) (string, bool) {
	return PamAdd(CopiedTag+vendorPath+"\n"+vendorText, PamLine(service))
}
