package main

import (
	"errors"
	"os"
)

const wifiStabilityModprobePath = "/etc/modprobe.d/mupibox-wifi-stability.conf"

func setRTW88DeepLPSDisabled(disabled bool) (bool, error) {
	content := "# Managed by MuPiBox-NG. Applied on next driver load/reboot.\n"
	content += "options " + "rtw88_core " + "disable_lps_deep=Y\n"
	if disabled {
		return writeFileIfChanged(wifiStabilityModprobePath, content)
	}
	if _, err := os.Stat(wifiStabilityModprobePath); errors.Is(err, os.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	if err := os.Remove(wifiStabilityModprobePath); err != nil {
		return false, err
	}
	return true, nil
}
