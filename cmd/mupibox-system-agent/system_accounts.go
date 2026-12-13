package main

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"os/user"
	"strings"
)

func buildAccountCredentialInput(accounts []string, secret string) (string, []string, error) {
	if len(secret) < 8 || len(secret) > 100 {
		return "", nil, errors.New("system password must contain 8..100 bytes")
	}
	if strings.ContainsAny(secret, ":\r\n") || strings.IndexByte(secret, 0) >= 0 {
		return "", nil, errors.New("system password contains unsupported characters")
	}
	if len(accounts) == 0 {
		return "", nil, errors.New("at least one system account is required")
	}
	allowed := map[string]bool{"root": true, "dietpi": true}
	seen := map[string]bool{}
	normalized := make([]string, 0, len(accounts))
	for _, account := range accounts {
		account = strings.TrimSpace(account)
		if !allowed[account] {
			return "", nil, fmt.Errorf("unsupported system account %q", account)
		}
		if seen[account] {
			continue
		}
		seen[account] = true
		normalized = append(normalized, account)
	}
	if len(normalized) == 0 {
		return "", nil, errors.New("at least one system account is required")
	}
	var builder strings.Builder
	for _, account := range normalized {
		builder.WriteString(account)
		builder.WriteByte(':')
		builder.WriteString(secret)
		builder.WriteByte('\n')
	}
	return builder.String(), normalized, nil
}
func systemPasswordTransientArgs(path string) []string {
	return []string{
		"--quiet", "--wait", "--pipe", "--collect",
		"--property=NoNewPrivileges=true",
		"--property=PrivateTmp=true",
		"--property=ProtectSystem=strict",
		"--property=ProtectHome=true",
		"--property=ReadWritePaths=/etc",
		path,
	}
}

func updateSystemAccountCredentials(ctx context.Context, accounts []string, secret string) error {
	input, normalized, err := buildAccountCredentialInput(accounts, secret)
	if err != nil {
		return err
	}
	for _, account := range normalized {
		if _, err := user.Lookup(account); err != nil {
			return fmt.Errorf("system account %s does not exist", account)
		}
	}
	path, err := exec.LookPath("chpasswd")
	if err != nil {
		return errors.New("system password tool is not installed")
	}

	// The long-running system agent intentionally runs with
	// ProtectSystem=strict, so /etc is read-only in its own mount namespace.
	// chpasswd needs to atomically update the shadow database and its lock/
	// temporary files below /etc. Run this one fixed binary as a short-lived
	// transient systemd service with only /etc made writable, while passing
	// the credential solely over stdin (never argv, environment or disk).
	if err := runCommandInput(ctx, input, "systemd-run", systemPasswordTransientArgs(path)...); err != nil {
		return fmt.Errorf("system password update failed: %w", err)
	}
	return nil
}
