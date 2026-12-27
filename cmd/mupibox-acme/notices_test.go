package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// Every module compiled in must appear with its licence text; notices.sh
// writes the file.
func TestNoticesMatchTheBuild(t *testing.T) {
	cmd := exec.Command("go", "list", "-mod=readonly", "-deps", "-f", "{{with .Module}}{{if not .Main}}===== {{.Path}} {{.Version}} ====={{end}}{{end}}", ".")
	cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH=arm64", "CGO_ENABLED=0")
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	notices, err := os.ReadFile("../../LICENSES/mupibox-acme-dependencies.txt")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line != "" && !seen[line] {
			seen[line] = true
			if !strings.Contains(string(notices), "\n"+line+"\n") {
				t.Errorf("run notices.sh: missing %s", line)
			}
		}
	}
	if have := strings.Count(string(notices), "\n===== "); len(seen) == 0 || have != len(seen) {
		t.Errorf("run notices.sh: %d listed, %d compiled in", have, len(seen))
	}
}
