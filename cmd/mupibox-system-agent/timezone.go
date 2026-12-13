package main

import (
	"context"
	"errors"
	"os"
	"strings"

	"mupibox/internal/systemtime"
)

func syncDietPiTimezone(path, timezone string) (bool, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	newline := string([]byte{10})
	lines := strings.Split(string(raw), newline)
	replacement := "AUTO_SETUP_TIMEZONE=" + timezone
	found := false
	changed := false
	for index, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "AUTO_SETUP_TIMEZONE=") {
			found = true
			if line != replacement {
				lines[index] = replacement
				changed = true
			}
		}
	}
	if !found {
		lines = append(lines, replacement)
		changed = true
	}
	if !changed {
		return false, nil
	}
	return true, os.WriteFile(path, []byte(strings.Join(lines, newline)), 0644)
}

func setTimezone(ctx context.Context, timezone string) (bool, error) {
	timezone = strings.TrimSpace(timezone)
	if err := systemtime.Validate(timezone); err != nil {
		return false, err
	}
	current, currentErr := systemtime.Current()
	changed := currentErr != nil || current != timezone
	if changed {
		if err := runCommand(ctx, "timedatectl", "set-timezone", timezone); err != nil {
			return false, err
		}
	}
	dietPiChanged, err := syncDietPiTimezone("/boot/dietpi.txt", timezone)
	if err != nil {
		return changed, err
	}
	return changed || dietPiChanged, nil
}
