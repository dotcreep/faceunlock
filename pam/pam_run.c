// Authenticates one user against the service "faceunlock-test" in a given
// configuration folder. It never asks for anything.
#include <security/pam_appl.h>
#include <stdio.h>
#include <stdlib.h>

static int talk(int n, const struct pam_message **msg, struct pam_response **resp, void *data) {
	(void)data;
	for (int i = 0; i < n; i++) {
		if (msg[i]->msg_style == PAM_PROMPT_ECHO_OFF || msg[i]->msg_style == PAM_PROMPT_ECHO_ON)
			return PAM_CONV_ERR; // a prompt means the token was not set
		printf("message: %s\n", msg[i]->msg);
	}
	*resp = calloc(n, sizeof **resp);
	return *resp ? PAM_SUCCESS : PAM_BUF_ERR;
}

int main(int argc, char **argv) {
	if (argc != 3)
		return 2;
	struct pam_conv conv = {talk, NULL};
	pam_handle_t *h;
	if (pam_start_confdir("faceunlock-test", argv[2], &conv, argv[1], &h) != PAM_SUCCESS)
		return 2;
	int r = pam_authenticate(h, 0);
	printf("result=%s\n", r == PAM_SUCCESS ? "success" : "failure");
	pam_end(h, r);
	return r != PAM_SUCCESS;
}
