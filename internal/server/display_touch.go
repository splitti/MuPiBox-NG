package server

import "strings"

func touchRotationInConfig(lines []string) (int, bool) {
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line != "dtoverlay=vc4-kms-dsi-7inch" && !strings.HasPrefix(line, "dtoverlay=vc4-kms-dsi-7inch,") {
			continue
		}
		x, y := false, false
		for _, part := range strings.Split(line, ",")[1:] {
			if part == "invx" || part == "invx=1" {
				x = true
			}
			if part == "invy" || part == "invy=1" {
				y = true
			}
		}
		if x && y {
			return 180, true
		}
		return 0, true
	}
	return 0, false
}
