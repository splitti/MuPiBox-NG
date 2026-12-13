package main

import (
	"slices"
	"strings"
	"testing"
)

func TestBuildAccountCredentialInputDeduplicatesAndNeverDropsAccounts(t *testing.T) {
	input, accounts, err := buildAccountCredentialInput([]string{"root", "dietpi", "root"}, "ExampleValue123")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(accounts, []string{"root", "dietpi"}) {
		t.Fatalf("accounts=%v", accounts)
	}
	if input != "root:ExampleValue123\ndietpi:ExampleValue123\n" {
		t.Fatalf("unexpected credential input %q", input)
	}
}

func TestSystemPasswordRunsInNarrowTransientService(t *testing.T) {
	args := systemPasswordTransientArgs("/usr/sbin/chpasswd")
	joined := strings.Join(args, " ")
	for _, required := range []string{
		"--wait", "--pipe", "--collect",
		"--property=ProtectSystem=strict",
		"--property=ReadWritePaths=/etc",
		"/usr/sbin/chpasswd",
	} {
		if !strings.Contains(joined, required) {
			t.Fatalf("transient tool args missing %q: %v", required, args)
		}
	}
	if args[len(args)-1] != "/usr/sbin/chpasswd" {
		t.Fatalf("tool must be the fixed executable, got %q", args[len(args)-1])
	}
}
