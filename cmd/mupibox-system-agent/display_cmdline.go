package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// enabledDSIVideoCmdline corrects DietPi's boot-time connector flag without
// touching other video= arguments or unrelated kernel boot parameters.
// Linux video=...d disables a connector, even if the Admin requested --enable.
// Qt Quick scene rotation is handled separately by Main.qml.
func enabledDSIVideoCmdline(raw, connector, mode string, rotation int) string {
	tokens := strings.Fields(raw)
	prefix := "video=" + connector + ":"
	replacement := prefix + mode + "e"
	found := false
	output := make([]string, 0, len(tokens)+1)
	for _, token := range tokens {
		if !strings.HasPrefix(token, prefix) {
			output = append(output, token)
			continue
		}
		if found {
			// Multiple contradictory video= rules for the same connector
			// can re-disable a repaired panel. Keep exactly one.
			continue
		}
		found = true
		// Keep supported extra flags (e.g. panel_orientation=), but use
		// the chosen Admin rotation and a guaranteed enabled connector.
		extras := strings.Split(strings.TrimPrefix(token, prefix), ",")
		replacementParts := []string{replacement, "rotate=" + strconv.Itoa(rotation)}
		for _, extra := range extras[1:] {
			if extra != "" && !strings.HasPrefix(extra, "rotate=") {
				replacementParts = append(replacementParts, extra)
			}
		}
		output = append(output, strings.Join(replacementParts, ","))
	}
	if !found {
		output = append(output, replacement+",rotate="+strconv.Itoa(rotation))
	}
	return strings.Join(output, " ") + "\n"
}

func raspberryPiCmdlinePath() (string, error) {
	for _, path := range []string{"/boot/firmware/cmdline.txt", "/boot/cmdline.txt"} {
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return path, nil
		}
	}
	return "", fmt.Errorf("Raspberry Pi kernel cmdline.txt was not found")
}

// Preserve existing ownership/permissions and use same-directory rename on
// the boot filesystem, so a failed write never truncates the boot arguments.
func writeDisplayCmdlineAtomic(path, content string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".mupibox-cmdline-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	if _, err = temp.WriteString(content); err == nil {
		err = temp.Chmod(info.Mode().Perm())
	}
	if err == nil {
		err = temp.Sync()
	}
	if closeErr := temp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = os.Rename(temp.Name(), path); err != nil {
		return err
	}
	return nil
}

func repairEnabledDSIVideo(path, connector, mode string, rotation int) error {
	original, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	fixed := enabledDSIVideoCmdline(string(original), connector, mode, rotation)
	if fixed == string(original) {
		return nil
	}
	return writeDisplayCmdlineAtomic(path, fixed)
}
