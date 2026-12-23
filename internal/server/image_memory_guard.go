package server

import (
	"bufio"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"net/http"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
)

// Full-screen admin uploads (app background, splash designer background,
// custom splash) decode the whole image before they re-encode it as JPEG.
// A small file can describe a huge bitmap: a 0.2 MB 16-bit PNG with
// 7680×4320 pixels needs about 500 MB to process, more than a 512 MB or
// 1 GB Raspberry Pi can spare. beginImageDecode estimates the peak from the
// image header before decoding and compares it with the memory the box can
// spare right now.
const (
	// The largest decode allowed even on boxes with plenty of memory.
	imageDecodeCap = 256 << 20
	// The budget when MemAvailable cannot be read.
	imageDecodeFallback = 128 << 20
	// Above this estimate the heap is returned to the OS right after the
	// upload, so the spike does not stay resident on small boxes.
	imageDecodeReleaseAbove = 32 << 20
)

// availableMemory returns MemAvailable in bytes; tests replace it.
var availableMemory = readMemAvailable

// imageDecodeMu keeps the peaks of concurrent uploads from adding up.
var imageDecodeMu sync.Mutex

type imageTooLargeError struct {
	Width, Height         int
	NeededMB, AvailableMB uint64
}

func (e *imageTooLargeError) Error() string {
	return fmt.Sprintf("image is too large for this box: %d×%d pixels need about %d MB of memory to process, %d MB are available; use a smaller image, for example a JPEG with 1920×1080 pixels",
		e.Width, e.Height, e.NeededMB, e.AvailableMB)
}

// imageUploadProblem answers a rejected upload with a code and the numbers,
// so the admin UI can show a translated message. It reports whether err was
// such a rejection.
func imageUploadProblem(w http.ResponseWriter, err error) bool {
	var tooLarge *imageTooLargeError
	if !errors.As(err, &tooLarge) {
		return false
	}
	jsonResponse(w, http.StatusRequestEntityTooLarge, map[string]any{
		"error": tooLarge.Error(), "code": "image_too_large_for_memory",
		"width": tooLarge.Width, "height": tooLarge.Height,
		"needed_mb": tooLarge.NeededMB, "available_mb": tooLarge.AvailableMB,
	})
	return true
}

func imageDecodeBudget() uint64 {
	available, ok := availableMemory()
	if !ok {
		return imageDecodeFallback
	}
	// Leave at least half of the available memory to the UI, the audio
	// services and the page cache.
	return min(available/2, imageDecodeCap)
}

// beginImageDecode admits one decode at a time if its estimated peak fits
// the budget. The returned release must be called once the decoded image is
// no longer referenced.
func beginImageDecode(raw []byte, cfg image.Config, format string) (func(), error) {
	need := estimateImageDecodeBytes(raw, cfg, format)
	imageDecodeMu.Lock()
	if budget := imageDecodeBudget(); need > budget {
		imageDecodeMu.Unlock()
		return nil, &imageTooLargeError{Width: cfg.Width, Height: cfg.Height, NeededMB: ceilMB(need), AvailableMB: budget >> 20}
	}
	return func() {
		if need > imageDecodeReleaseAbove {
			debug.FreeOSMemory()
		}
		imageDecodeMu.Unlock()
	}, nil
}

func ceilMB(n uint64) uint64 { return (n + 1<<20 - 1) >> 20 }

// estimateImageDecodeBytes is the peak heap of image.Decode plus jpeg.Encode
// per pixel, calibrated with Go 1.26 on 3840×2160 test images (bytes per
// pixel):
//
//	JPEG baseline     gray 1, 4:2:0 1.5, 4:4:4 3, CMYK 12
//	JPEG progressive  five times baseline (int32 coefficients per sample)
//	PNG               gray or palette 1, RGB 4, RGBA 8, gray 16-bit 4,
//	                  RGB or RGBA 16-bit 16
//
// Formats the decoder converts on the generic path cost extra because the
// JPEG encoder then reads them pixel by pixel.
func estimateImageDecodeBytes(raw []byte, cfg image.Config, format string) uint64 {
	perPixel := 16.0
	switch format {
	case "jpeg":
		perPixel = jpegBytesPerPixel(raw, cfg.ColorModel)
	case "png":
		perPixel = pngBytesPerPixel(raw, cfg.ColorModel)
	}
	return uint64(math.Ceil(float64(cfg.Width) * float64(cfg.Height) * perPixel))
}

func jpegBytesPerPixel(raw []byte, model color.Model) float64 {
	samples, components, progressive, ok := jpegFrame(raw)
	if !ok {
		// Unknown layout: assume the most expensive one.
		samples, components, progressive = 3, 3, true
		switch model {
		case color.GrayModel:
			samples, components = 1, 1
		case color.CMYKModel:
			samples, components = 4, 4
		}
	}
	perPixel := samples
	if components == 3 && samples == 3 {
		// Without subsampling an Adobe RGB JPEG decodes to 4-byte RGBA.
		perPixel = 4
	}
	if progressive {
		perPixel += 4 * samples
	}
	if components == 4 {
		perPixel += 2 * samples
	}
	return perPixel
}

// jpegFrame reads the frame header: samples per pixel over all components
// (1 for gray, 1.5 for 4:2:0, 3 for 4:4:4), component count and whether
// the image is progressive.
func jpegFrame(raw []byte) (samples float64, components int, progressive, ok bool) {
	if len(raw) < 4 || raw[0] != 0xFF || raw[1] != 0xD8 {
		return 0, 0, false, false
	}
	for i := 2; i+4 <= len(raw); {
		if raw[i] != 0xFF {
			return 0, 0, false, false
		}
		marker := raw[i+1]
		if marker == 0xFF { // fill byte
			i++
			continue
		}
		if marker == 0x01 || (marker >= 0xD0 && marker <= 0xD8) {
			i += 2
			continue
		}
		length := int(raw[i+2])<<8 | int(raw[i+3])
		if length < 2 || i+2+length > len(raw) {
			return 0, 0, false, false
		}
		segment := raw[i+4 : i+2+length]
		switch marker {
		case 0xC0, 0xC1, 0xC2:
			if len(segment) < 6 {
				return 0, 0, false, false
			}
			n := int(segment[5])
			if n < 1 || n > 4 || len(segment) < 6+3*n {
				return 0, 0, false, false
			}
			hMax, vMax, sum := 1, 1, 0
			for c := range n {
				h, v := int(segment[7+3*c]>>4), int(segment[7+3*c]&0x0F)
				if h < 1 || v < 1 {
					return 0, 0, false, false
				}
				hMax, vMax, sum = max(hMax, h), max(vMax, v), sum+h*v
			}
			return float64(sum) / float64(hMax*vMax), n, marker == 0xC2, true
		case 0xDA, 0xD9: // scan or end before a frame header
			return 0, 0, false, false
		}
		i += 2 + length
	}
	return 0, 0, false, false
}

func pngBytesPerPixel(raw []byte, model color.Model) float64 {
	decoded, encode := 8.0, 8.0
	if _, paletted := model.(color.Palette); paletted {
		decoded, encode = 1, 0
	} else {
		switch model {
		case color.GrayModel:
			decoded, encode = 1, 0
		case color.Gray16Model:
			decoded, encode = 2, 2
		case color.RGBAModel:
			decoded, encode = 4, 0
		case color.NRGBAModel:
			decoded, encode = 4, 4
		}
	}
	// Adam7 interlacing decodes every pass into its own image first. The
	// interlace byte is the last field of the IHDR chunk.
	if len(raw) > 28 && string(raw[12:16]) == "IHDR" && raw[28] == 1 {
		decoded *= 2
	}
	return decoded + encode
}

func readMemAvailable() (uint64, bool) {
	file, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, false
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) >= 2 && fields[0] == "MemAvailable:" {
			kib, err := strconv.ParseUint(fields[1], 10, 64)
			return kib << 10, err == nil
		}
	}
	return 0, false
}
