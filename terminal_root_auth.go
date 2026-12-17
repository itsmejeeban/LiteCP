package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os/exec"
	"strings"
	"time"
)

var errTerminalRootPasswordRejected = errors.New("Root password verification failed. Check the password and ensure the root account has an unlocked password")

// Verify with the host's libcrypt so the web/broker never reads password hashes.
// The password travels only over stdin to a short-lived child of the broker.
const terminalRootAuth = `
import ctypes, hmac, json, sys, time

def load_crypt():
    for library in ("libcrypt.so.2", "libcrypt.so.1"):
        try:
            return ctypes.CDLL(library).crypt
        except (OSError, AttributeError):
            continue
    raise OSError("No usable libcrypt library")

stage = "request"
try:
    password = json.loads(sys.stdin.buffer.readline(32768))["password"]
    if not isinstance(password, str) or not password or len(password) > 4096 or "\0" in password:
        raise ValueError()
    stage = "shadow"
    with open("/etc/shadow", encoding="utf-8") as shadow:
        account = next(line.strip().split(":") for line in shadow if line.startswith("root:"))
    stored = account[1]
    today = int(time.time() // 86400)
    if len(account) < 8 or (account[7] and int(account[7]) >= 0 and today >= int(account[7])):
        raise ValueError()
    if account[2] == "0" or (account[2] and account[4] and int(account[4]) >= 0 and today >= int(account[2]) + int(account[4])):
        raise ValueError()
    if not stored or stored.startswith(("!", "*")):
        raise ValueError()
    stage = "libcrypt"
    crypt = load_crypt()
    crypt.argtypes = [ctypes.c_char_p, ctypes.c_char_p]
    crypt.restype = ctypes.c_char_p
    actual = crypt(password.encode("utf-8"), stored.encode("ascii"))
    password = None
    if actual is None or actual.startswith(b"*"):
        raise OSError("libcrypt could not process the password hash")
    if not hmac.compare_digest(actual, stored.encode("ascii")):
        raise ValueError()
    print("verified")
except ValueError:
    print("rejected")
except Exception:
    print("failed:" + stage)
`

func verifyTerminalRootPassword(ctx context.Context, password string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	data, _ := json.Marshal(map[string]string{"password": password})
	cmd := exec.CommandContext(ctx, "/usr/bin/python3", "-I", "-c", terminalRootAuth)
	cmd.Stdin = strings.NewReader(string(data) + "\n")
	output, err := cmd.Output()
	if err != nil {
		log.Printf("Terminal password checker could not run: %v", err)
	} else {
		switch strings.TrimSpace(string(output)) {
		case "verified":
			return nil
		case "rejected":
			return errTerminalRootPasswordRejected
		case "failed:shadow":
			log.Print("Terminal password checker could not read the local root account")
		case "failed:libcrypt":
			log.Print("Terminal password checker could not use the host's libcrypt")
		default:
			log.Print("Terminal password checker returned an unexpected result")
		}
	}
	return errors.New("The server could not run the terminal password checker. See the LiteCP broker log for details")
}
