package server

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os/exec"
	"time"
)

const galleryPictureLimit = 16 << 20

// Two conversions at a time leave the player its share of a Pi.
var galleryConvertSlots = make(chan struct{}, 2)

// The touch display cannot show WebP, which photo servers like to use for their
// previews. ffmpeg is part of every box; larger than any display is not needed.
var galleryWebPToJPEG = func(ctx context.Context, webp []byte) ([]byte, error) {
	select {
	case galleryConvertSlots <- struct{}{}:
		defer func() { <-galleryConvertSlots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "nice", "-n", "10", "ffmpeg", "-nostdin", "-hide_banner", "-loglevel", "error",
		"-f", "webp_pipe", "-i", "pipe:0", "-frames:v", "1",
		"-vf", "scale=w='min(1920,iw)':h='min(1920,ih)':force_original_aspect_ratio=decrease", "-q:v", "3", "-c:v", "mjpeg", "-f", "image2pipe", "pipe:1")
	cmd.Stdin = bytes.NewReader(webp)
	return cmd.Output()
}

// writeGalleryPicture passes on a preview. Its first bytes decide what it is:
// some servers name every file "application/octet-stream".
func writeGalleryPicture(w http.ResponseWriter, r *http.Request, body io.Reader) {
	data, err := io.ReadAll(io.LimitReader(body, galleryPictureLimit+1))
	kind := http.DetectContentType(data)
	if err == nil && len(data) <= galleryPictureLimit && kind == "image/webp" {
		if data, err = galleryWebPToJPEG(r.Context(), data); err == nil {
			kind = http.DetectContentType(data)
		}
	}
	if err != nil || len(data) > galleryPictureLimit || kind != "image/jpeg" && kind != "image/png" {
		problem(w, http.StatusBadGateway, errors.New("preview unavailable"))
		return
	}
	w.Header().Set("Content-Type", kind)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=300")
	_, _ = w.Write(data)
}
