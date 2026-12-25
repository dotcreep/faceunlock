#!/bin/sh
# Runs pam_faceunlock.so in a real PAM stack without root: a private
# configuration folder, a fake helper and a fake shadow file.
set -eu
module=$(realpath "$1")
here=$(dirname "$(realpath "$0")")
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT

gcc -Wall -Wextra -Werror -o "$dir/run" "$here/pam_run.c" -lpam
user=$(id -un)
printf '%s:%s:20000:0:99999:7:::\n' "$user" "$(openssl passwd -6 -salt testsalt right-password)" >"$dir/shadow"

# The second rule stands for pam_unix: it passes only if the token is already
# set to the right password.
cat >"$dir/token" <<'EOF'
#!/bin/sh
[ "$(tr -d '\0')" = right-password ]
EOF
chmod +x "$dir/token"

check() { # name, helper body, expected result
	printf '#!/bin/sh\n%s\n' "$2" >"$dir/helper"
	chmod +x "$dir/helper"
	printf 'auth sufficient %s helper=%s shadow=%s\nauth requisite pam_exec.so quiet expose_authtok %s\nauth required pam_permit.so\n' \
		"$module" "$dir/helper" "$dir/shadow" "$dir/token" >"$dir/faceunlock-test"
	got=$("$dir/run" "$dir" "$user" </dev/null) || true
	case "$got" in
	*"$3"*) echo "ok   $1" ;;
	*) echo "FAIL $1: $got" && exit 1 ;;
	esac
}

check "face accepted, no saved password" 'echo "I Looking"; exit 0' "result=success"
check "face refused falls through to the password rules" 'exit 1' "result=failure"
check "missing helper behaves like a refusal" 'exit 127' "result=failure"
check "saved password is handed to the rules below" 'echo "S right-password"; exit 0' "result=success"
check "old saved password is not handed on" 'echo "S old-password"; exit 0' "out of date"
check "no password without an accepted face" 'echo "S right-password"; exit 1' "result=failure"

# Without shadow= the system's own helper decides; it must refuse a wrong one.
printf '#!/bin/sh\necho "S surely-not-the-password"; exit 0\n' >"$dir/helper"
printf 'auth sufficient %s helper=%s\nauth required pam_permit.so\n' "$module" "$dir/helper" >"$dir/faceunlock-test"
case $("$dir/run" "$dir" "$user" </dev/null || true) in
*"out of date"*) echo "ok   the system check refuses a wrong password" ;;
*) echo "FAIL system password check" && exit 1 ;;
esac
