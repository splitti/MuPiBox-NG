package main

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"time"
)

// kmsgrab discovers the active plane's native software format. hwdownload
// must use that exact format; conversion for the encoder happens afterwards.
var kmsFormatPattern = regexp.MustCompile("\\[kmsgrab[^\\]\\r\\n]*\\] Format is ([a-z0-9_]+), from DRM format")

func parseKMSPixelFormat(output string) (string, error) {
	match := kmsFormatPattern.FindStringSubmatch(output)
	if len(match) != 2 {
		return "", fmt.Errorf("kmsgrab did not report the active framebuffer pixel format")
	}
	return match[1], nil
}

var detectKMSPixelFormat = func(ctx context.Context, ffmpeg, card string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	// A zero-duration null output initializes kmsgrab without downloading or
	// encoding frames, so probing also works for RGB565 and other native formats.
	output, err := exec.CommandContext(ctx, ffmpeg,
		"-nostdin", "-hide_banner", "-loglevel", "verbose",
		"-device", card, "-f", "kmsgrab", "-i", "-",
		"-t", "0", "-f", "null", "-",
	).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("probe KMS pixel format: %w: %s", err, output)
	}
	return parseKMSPixelFormat(string(output))
}

func kmsDownloadFilter(pixelFormat string) string {
	return "hwdownload,format=" + pixelFormat
}
