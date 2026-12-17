package main

import (
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
)

func TestTerminalRootAuthentication(t *testing.T) {
	python, err := exec.LookPath("python")
	if err != nil {
		python, err = exec.LookPath("python3")
	}
	if err != nil {
		t.Skip("Python unavailable")
	}
	for _, tc := range []struct {
		name, password, account, library, output string
	}{
		{"modern libcrypt", "correct", "root:$6$fixture:20000:0:99999:7:::", "libcrypt.so.2", "verified"},
		{"legacy libcrypt", "correct", "root:$6$fixture:20000:0:99999:7:::", "libcrypt.so.1", "verified"},
		{"missing libcrypt", "correct", "root:$6$fixture:20000:0:99999:7:::", "", "failed:libcrypt"},
		{"missing root account", "correct", "other:$6$fixture:20000:0:99999:7:::", "libcrypt.so.2", "failed:shadow"},
		{"wrong", "incorrect", "root:$6$fixture:20000:0:99999:7:::", "libcrypt.so.2", "rejected"},
		{"locked", "correct", "root:!$6$fixture:20000:0:99999:7:::", "libcrypt.so.2", "rejected"},
		{"empty hash", "correct", "root::20000:0:99999:7:::", "libcrypt.so.2", "rejected"},
		{"expired", "correct", "root:$6$fixture:20000:0:99999:7::1:", "libcrypt.so.2", "rejected"},
		{"nul", "correct\x00", "root:$6$fixture:20000:0:99999:7:::", "libcrypt.so.2", "rejected"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			account, _ := json.Marshal(tc.account + "\n")
			library, _ := json.Marshal(tc.library)
			// A memory-only shadow file and crypt stub exercise the gate without
			// reading an OS account or changing any real password.
			prelude := `import builtins, ctypes, io
class FakeCrypt:
    def __call__(self, password, salt):
        return b"$6$fixture" if password == b"correct" else b"wrong"
class FakeLibrary:
    crypt = FakeCrypt()
def load_library(name):
    if name != ` + string(library) + `:
        raise OSError("not installed")
    return FakeLibrary()
ctypes.CDLL = load_library
builtins.open = lambda *args, **kwargs: io.StringIO(` + string(account) + `)
`
			cmd := exec.Command(python, "-c", prelude+terminalRootAuth)
			payload, _ := json.Marshal(map[string]string{"password": tc.password})
			cmd.Stdin = strings.NewReader(string(payload) + "\n")
			output, err := cmd.CombinedOutput()
			if (err == nil) != (tc.output != "") || strings.TrimSpace(string(output)) != tc.output {
				t.Fatalf("authentication outcome mismatch: %v %s", err, output)
			}
			if strings.Contains(string(output), tc.password) && tc.password != "" {
				t.Fatal("Password leaked to output")
			}
		})
	}
}
