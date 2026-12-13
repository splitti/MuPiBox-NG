package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// Every third-party Go module compiled into a shipped binary must carry its
// license text in THIRD_PARTY_NOTICES (MIT/BSD require reproducing it in
// binary distributions; the About page serves this file). Indirect modules
// count too: zeroconf pulled in miekg/dns, backoff, x/net and x/crypto
// without the notices being updated.
func TestThirdPartyNoticesCoverEveryCompiledModule(t *testing.T) {
	root := filepath.Join("..", "..")
	cmd := exec.Command("go", "list", "-deps", "-f", "{{with .Module}}{{.Path}}{{end}}", "./cmd/...")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH=arm64", "CGO_ENABLED=1")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	notices, err := os.ReadFile(filepath.Join(root, "THIRD_PARTY_NOTICES.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(notices)
	seen := map[string]bool{}
	var missing []string
	for _, module := range strings.Fields(string(out)) {
		if module == "mupibox" || seen[module] {
			continue
		}
		seen[module] = true
		if !strings.Contains(text, "### "+module+" (") {
			missing = append(missing, module)
		}
	}
	if len(seen) == 0 {
		t.Fatal("go list reported no third-party modules; the check would be vacuous")
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Fatalf("THIRD_PARTY_NOTICES.md lacks a license section (\"### <module> (<license>)\") for: %s", strings.Join(missing, ", "))
	}
}
