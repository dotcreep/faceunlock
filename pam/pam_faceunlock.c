// pam_faceunlock: face sign-in for GDM. It runs the faceunlock helper and, when
// a saved password comes back, sets it as PAM_AUTHTOK so the normal password
// rules below check it and the keyring opens. It never replaces those rules on
// failure: every error returns PAM_IGNORE.
//
// Arguments, for testing (they come from the root-owned PAM file):
//   helper=PATH   shadow=PATH
#define _GNU_SOURCE
#include <crypt.h>
#include <errno.h>
#include <fcntl.h>
#include <security/pam_ext.h>
#include <security/pam_modules.h>
#include <shadow.h>
#include <signal.h>
#include <spawn.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/wait.h>
#include <syslog.h>
#include <unistd.h>

#define HELPER "/usr/local/libexec/faceunlock/faceunlock"
#define LINE_MAX_LEN 600

// system_accepts asks unix_chkpwd, the helper pam_unix uses. SELinux lets login
// programs run it even where they may not read /etc/shadow themselves.
static int system_accepts(const char *user, const char *secret) {
	int fd[2];
	if (pipe2(fd, O_CLOEXEC) != 0)
		return 0;
	// The password is short enough to fit in the pipe before anyone reads it.
	ssize_t length = (ssize_t)strlen(secret) + 1;
	int written = write(fd[1], secret, length) == length;
	close(fd[1]);

	char path[] = "/usr/sbin/unix_chkpwd", name[256], mode[] = "nonull";
	int fits = snprintf(name, sizeof name, "%s", user) < (int)sizeof name;
	char *args[] = {path, name, mode, NULL}, *envp[] = {NULL};
	posix_spawn_file_actions_t actions;
	posix_spawn_file_actions_init(&actions);
	posix_spawn_file_actions_adddup2(&actions, fd[0], 0);
	posix_spawn_file_actions_addopen(&actions, 1, "/dev/null", O_WRONLY, 0);
	posix_spawn_file_actions_addopen(&actions, 2, "/dev/null", O_WRONLY, 0);
	pid_t pid;
	int spawned = written && fits && posix_spawn(&pid, path, &actions, NULL, args, envp) == 0;
	posix_spawn_file_actions_destroy(&actions);
	close(fd[0]);
	if (!spawned)
		return 0;
	int status;
	pid_t got;
	do {
		got = waitpid(pid, &status, 0);
	} while (got < 0 && errno == EINTR);
	return got == pid && WIFEXITED(status) && WEXITSTATUS(status) == 0;
}

// password_current reports whether secret still is the user's password. With
// shadow_path, for testing, it checks that file instead of asking the system.
static int password_current(const char *user, const char *secret, const char *shadow_path) {
	struct sigaction deflt = {.sa_handler = SIG_DFL}, saved;
	if (!shadow_path) {
		sigaction(SIGCHLD, &deflt, &saved);
		int accepted = system_accepts(user, secret);
		sigaction(SIGCHLD, &saved, NULL);
		return accepted;
	}
	char buf[4096];
	struct spwd entry, *found = NULL;
	FILE *f = fopen(shadow_path, "re");
	if (!f)
		return 0;
	while (fgetspent_r(f, &entry, buf, sizeof buf, &found) == 0 && found)
		if (strcmp(found->sp_namp, user) == 0)
			break;
	fclose(f);
	if (!found || !found->sp_pwdp || found->sp_pwdp[0] != '$')
		return 0;
	struct crypt_data *data = calloc(1, sizeof *data);
	if (!data)
		return 0;
	char *hash = crypt_r(secret, found->sp_pwdp, data);
	int same = hash && strcmp(hash, found->sp_pwdp) == 0;
	explicit_bzero(data, sizeof *data);
	free(data);
	return same;
}

static int env_entry(char *out, size_t size, const char *name, const char *value) {
	int n = snprintf(out, size, "%s=%s", name, value ? value : "");
	return n > 0 && (size_t)n < size;
}

PAM_EXTERN int pam_sm_authenticate(pam_handle_t *pamh, int flags, int argc, const char **argv) {
	const char *helper = HELPER, *shadow_path = NULL;
	for (int i = 0; i < argc; i++) {
		if (strncmp(argv[i], "helper=", 7) == 0)
			helper = argv[i] + 7;
		else if (strncmp(argv[i], "shadow=", 7) == 0)
			shadow_path = argv[i] + 7;
	}

	const char *user = NULL, *service = NULL, *rhost = NULL;
	if (pam_get_user(pamh, &user, NULL) != PAM_SUCCESS || !user || !*user)
		return PAM_IGNORE;
	pam_get_item(pamh, PAM_SERVICE, (const void **)&service);
	pam_get_item(pamh, PAM_RHOST, (const void **)&rhost);

	char e_type[] = "PAM_TYPE=auth", e_user[300], e_service[300], e_rhost[300];
	if (!env_entry(e_user, sizeof e_user, "PAM_USER", user) ||
	    !env_entry(e_service, sizeof e_service, "PAM_SERVICE", service) ||
	    !env_entry(e_rhost, sizeof e_rhost, "PAM_RHOST", rhost))
		return PAM_IGNORE;
	char *envp[] = {e_type, e_user, e_service, e_rhost, NULL};
	char arg0[] = "faceunlock", arg1[] = "pam-secret";
	char *args[] = {arg0, arg1, NULL};

	int fd[2];
	if (pipe2(fd, O_CLOEXEC) != 0)
		return PAM_IGNORE;

	// The host program may ignore SIGCHLD, which would hide the exit status.
	struct sigaction deflt = {.sa_handler = SIG_DFL}, saved;
	sigaction(SIGCHLD, &deflt, &saved);

	posix_spawn_file_actions_t actions;
	posix_spawn_file_actions_init(&actions);
	posix_spawn_file_actions_addopen(&actions, 0, "/dev/null", O_RDONLY, 0);
	posix_spawn_file_actions_adddup2(&actions, fd[1], 1);
	posix_spawn_file_actions_addopen(&actions, 2, "/dev/null", O_WRONLY, 0);
	pid_t pid;
	int spawned = posix_spawn(&pid, helper, &actions, NULL, args, envp);
	posix_spawn_file_actions_destroy(&actions);
	close(fd[1]);

	char secret[LINE_MAX_LEN] = "";
	int ok = 0;
	if (spawned == 0) {
		FILE *out = fdopen(fd[0], "r");
		if (out) {
			char line[LINE_MAX_LEN], buffer[BUFSIZ];
			setvbuf(out, buffer, _IOFBF, sizeof buffer);
			while (fgets(line, sizeof line, out)) {
				line[strcspn(line, "\n")] = '\0';
				if (strncmp(line, "I ", 2) == 0 && !(flags & PAM_SILENT))
					pam_info(pamh, "%s", line + 2);
				else if (strncmp(line, "S ", 2) == 0)
					memcpy(secret, line + 2, strlen(line + 2) + 1);
				explicit_bzero(line, sizeof line);
			}
			fclose(out);
			explicit_bzero(buffer, sizeof buffer);
		} else {
			close(fd[0]);
		}
		int status;
		pid_t got;
		do {
			got = waitpid(pid, &status, 0);
		} while (got < 0 && errno == EINTR);
		ok = got == pid && WIFEXITED(status) && WEXITSTATUS(status) == 0;
	} else {
		close(fd[0]);
		pam_syslog(pamh, LOG_ERR, "cannot run %s: %s", helper, strerror(spawned));
	}
	sigaction(SIGCHLD, &saved, NULL);

	int result = PAM_IGNORE;
	if (ok) {
		result = PAM_SUCCESS;
		if (*secret) {
			if (!password_current(user, secret, shadow_path)) {
				if (!(flags & PAM_SILENT))
					pam_info(pamh, "The password saved for the keyring is out of date");
			} else if (pam_set_item(pamh, PAM_AUTHTOK, secret) == PAM_SUCCESS) {
				// Let pam_unix accept it, so the modules that open the keyring run.
				result = PAM_IGNORE;
			}
		}
	}
	explicit_bzero(secret, sizeof secret);
	return result;
}

PAM_EXTERN int pam_sm_setcred(pam_handle_t *pamh, int flags, int argc, const char **argv) {
	(void)pamh, (void)flags, (void)argc, (void)argv;
	return PAM_SUCCESS;
}
