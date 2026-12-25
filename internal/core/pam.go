package core

import "strings"

const pamMark = "# faceunlock"

// PamLine makes the face check enough on its own, and ignored when it fails, so
// the password flow below it stays as it was.
const PamLine = "auth       sufficient   pam_exec.so quiet stdout /usr/local/libexec/faceunlock/faceunlock pam " + pamMark

// PamAdd puts PamLine before the first auth rule. It reports false when there is
// no auth rule, and leaves a file that already has the line unchanged.
func PamAdd(text string) (string, bool) {
	if strings.Contains(text, PamLine) {
		return text, true
	}
	lines := strings.Split(PamRemove(text), "\n")
	for i, l := range lines {
		f := strings.Fields(l)
		if len(f) > 0 && strings.TrimPrefix(f[0], "-") == "auth" {
			out := append([]string{}, lines[:i]...)
			out = append(out, PamLine)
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
