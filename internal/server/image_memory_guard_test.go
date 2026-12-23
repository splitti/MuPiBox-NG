package server

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"mupibox/internal/store"
)

// withAvailableMemory replaces MemAvailable for one test.
func withAvailableMemory(t *testing.T, bytes uint64, ok bool) {
	t.Helper()
	previous := availableMemory
	availableMemory = func() (uint64, bool) { return bytes, ok }
	t.Cleanup(func() { availableMemory = previous })
}

// syntheticPNG is a valid PNG header for a large image with almost no data:
// enough for image.DecodeConfig, the shape of a decompression bomb.
func syntheticPNG(width, height uint32, bitDepth, colorType, interlace byte) []byte {
	var b bytes.Buffer
	b.WriteString("\x89PNG\r\n\x1a\n")
	chunk := func(kind string, data []byte) {
		_ = binary.Write(&b, binary.BigEndian, uint32(len(data)))
		b.WriteString(kind)
		b.Write(data)
		_ = binary.Write(&b, binary.BigEndian, crc32.ChecksumIEEE(append([]byte(kind), data...)))
	}
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:], width)
	binary.BigEndian.PutUint32(ihdr[4:], height)
	ihdr[8], ihdr[9], ihdr[12] = bitDepth, colorType, interlace
	chunk("IHDR", ihdr)
	chunk("IEND", nil)
	return b.Bytes()
}

// syntheticJPEG is a JFIF frame header for a large image with no scan data.
// image.DecodeConfig stops at the frame header of a JFIF file. sampling
// holds H<<4|V per component.
func syntheticJPEG(width, height uint16, progressive bool, sampling ...byte) []byte {
	marker := byte(0xC0)
	if progressive {
		marker = 0xC2
	}
	segment := []byte{8, byte(height >> 8), byte(height), byte(width >> 8), byte(width), byte(len(sampling))}
	for i, s := range sampling {
		segment = append(segment, byte(i+1), s, 0)
	}
	jfif := []byte{0xFF, 0xE0, 0, 16, 'J', 'F', 'I', 'F', 0, 1, 1, 0, 0, 1, 0, 1, 0, 0}
	out := append([]byte{0xFF, 0xD8}, jfif...)
	out = append(out, 0xFF, marker, byte((len(segment)+2)>>8), byte(len(segment)+2))
	return append(append(out, segment...), 0xFF, 0xD9)
}

func estimatePerPixel(t *testing.T, raw []byte) float64 {
	t.Helper()
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("synthetic header not accepted by image.DecodeConfig: %v", err)
	}
	return float64(estimateImageDecodeBytes(raw, cfg, format)) / float64(cfg.Width*cfg.Height)
}

// The per-pixel estimates follow the lab calibration in
// estimateImageDecodeBytes and never fall below it.
func TestImageDecodeEstimateFollowsCalibration(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  []byte
		want float64
	}{
		{"jpeg gray", syntheticJPEG(3840, 2160, false, 0x11), 1},
		{"jpeg 4:2:0", syntheticJPEG(3840, 2160, false, 0x22, 0x11, 0x11), 1.5},
		{"jpeg 4:4:4", syntheticJPEG(3840, 2160, false, 0x11, 0x11, 0x11), 4},
		{"jpeg cmyk", syntheticJPEG(3840, 2160, false, 0x11, 0x11, 0x11, 0x11), 12},
		{"jpeg progressive gray", syntheticJPEG(3840, 2160, true, 0x11), 5},
		{"jpeg progressive 4:2:0", syntheticJPEG(3840, 2160, true, 0x22, 0x11, 0x11), 7.5},
		{"jpeg progressive 4:4:4", syntheticJPEG(3840, 2160, true, 0x11, 0x11, 0x11), 16},
		{"png gray", syntheticPNG(3840, 2160, 8, 0, 0), 1},
		{"png gray 16-bit", syntheticPNG(3840, 2160, 16, 0, 0), 4},
		{"png rgb", syntheticPNG(3840, 2160, 8, 2, 0), 4},
		{"png rgba", syntheticPNG(3840, 2160, 8, 6, 0), 8},
		{"png rgb 16-bit", syntheticPNG(3840, 2160, 16, 2, 0), 16},
		{"png rgba 16-bit", syntheticPNG(3840, 2160, 16, 6, 0), 16},
		{"png rgb interlaced", syntheticPNG(3840, 2160, 8, 2, 1), 8},
	} {
		if got := estimatePerPixel(t, tc.raw); math.Abs(got-tc.want) > 0.01 {
			t.Errorf("%s: %.2f bytes per pixel, want %.2f", tc.name, got, tc.want)
		}
	}
	// A header that cannot be parsed counts as the most expensive layout.
	if got := jpegBytesPerPixel([]byte{0xFF, 0xD8, 0xFF, 0xDA, 0, 2}, color.YCbCrModel); got != 16 {
		t.Fatalf("unknown JPEG layout: %.2f bytes per pixel, want 16", got)
	}
}

func TestImageDecodeBudgetUsesAvailableMemory(t *testing.T) {
	for _, tc := range []struct {
		available uint64
		ok        bool
		want      uint64
	}{
		{4 << 30, true, imageDecodeCap}, // 8 GB box: capped
		{600 << 20, true, 256 << 20},    // 1 GB box at rest
		{400 << 20, true, 200 << 20},    // 1 GB box with a web app open
		{180 << 20, true, 90 << 20},     // 512 MB box
		{0, false, imageDecodeFallback}, // no /proc/meminfo
	} {
		withAvailableMemory(t, tc.available, tc.ok)
		if got := imageDecodeBudget(); got != tc.want {
			t.Errorf("available %d MiB: budget %d MiB, want %d MiB", tc.available>>20, got>>20, tc.want>>20)
		}
	}
}

func TestBeginImageDecodeAdmitsOnlyWhatFits(t *testing.T) {
	bomb := syntheticPNG(7680, 4320, 16, 6, 0) // about 500 MiB to decode
	cfg, format, err := image.DecodeConfig(bytes.NewReader(bomb))
	if err != nil {
		t.Fatal(err)
	}
	withAvailableMemory(t, 64<<30, true)
	if release, err := beginImageDecode(bomb, cfg, format); err == nil {
		release()
		t.Fatal("16-bit 8K PNG admitted above the 256 MiB cap")
	}
	small := syntheticJPEG(1920, 1080, true, 0x11, 0x11, 0x11) // about 32 MiB
	smallCfg, smallFormat, err := image.DecodeConfig(bytes.NewReader(small))
	if err != nil {
		t.Fatal(err)
	}
	withAvailableMemory(t, 180<<20, true)
	release, err := beginImageDecode(small, smallCfg, smallFormat)
	if err != nil {
		t.Fatalf("1080p JPEG rejected on a 512 MB box: %v", err)
	}
	release()
	withAvailableMemory(t, 40<<20, true)
	release, err = beginImageDecode(small, smallCfg, smallFormat)
	if err == nil {
		release()
	}
	tooLarge, ok := err.(*imageTooLargeError)
	if !ok || tooLarge.Width != 1920 || tooLarge.NeededMB != 32 || tooLarge.AvailableMB != 20 {
		t.Fatalf("rejection %#v", err)
	}
	// The lock was released on both paths.
	if !imageDecodeMu.TryLock() {
		t.Fatal("decode lock still held")
	}
	imageDecodeMu.Unlock()
}

func realLargeJPEG(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewYCbCr(image.Rect(0, 0, width, height), image.YCbCrSubsampleRatio420)
	for i := range img.Y {
		img.Y[i] = byte(i)
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func realLargePNG(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	for i := range img.Pix {
		img.Pix[i] = byte(i * 7)
	}
	var b bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func imageUploadTestAPI(t *testing.T) (*API, string) {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.EnsureBoxSettings(store.NormalizeBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de", Theme: "modern-dark",
		Audio:   store.AudioSettings{StartupVolume: 20, MaxVolume: 60},
		Display: store.DisplaySettings{Brightness: 80, SplashMode: "theme"},
	})); err != nil {
		t.Fatal(err)
	}
	stateDir := t.TempDir()
	return &API{Store: db, Player: testPlayer(t), SplashStateDir: stateDir, SplashAssetsDir: t.TempDir()}, stateDir
}

func postImage(t *testing.T, handler http.Handler, path, field string, raw []byte) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile(field, "upload.img")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write(raw)
	_ = writer.Close()
	req := httptest.NewRequest(http.MethodPost, path, &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// A rejected upload answers with a code and the numbers and leaves the
// existing image byte for byte unchanged, on every full-screen upload route.
func TestOversizedImageUploadKeepsExistingImage(t *testing.T) {
	api, stateDir := imageUploadTestAPI(t)
	handler := api.Handler()
	withAvailableMemory(t, 600<<20, true) // 1 GB box at rest: 256 MiB budget
	routes := []struct{ path, field, file string }{
		{"/api/admin/background/custom", "background", api.appBackgroundCustomPath()},
		{"/api/admin/splash/designer/background", "background", api.splashDesignerBackgroundPath()},
		{"/api/admin/splash/custom", "splash", filepath.Join(stateDir, "custom-splash.jpg")},
	}
	designerConfig := api.splashDesignerConfigPath()
	existing := []byte("existing image, must stay")
	for _, route := range routes {
		if err := os.WriteFile(route.file, existing, 0640); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(designerConfig, []byte(`{"version":1}`), 0640)
	configBefore, _ := os.ReadFile(designerConfig)

	for _, bomb := range []struct {
		name string
		raw  []byte
	}{
		{"16-bit RGBA PNG 7680x4320", syntheticPNG(7680, 4320, 16, 6, 0)},
		{"progressive 4:4:4 JPEG 7680x4320", syntheticJPEG(7680, 4320, true, 0x11, 0x11, 0x11)},
	} {
		for _, route := range routes {
			rec := postImage(t, handler, route.path, route.field, bomb.raw)
			var payload map[string]any
			_ = json.Unmarshal(rec.Body.Bytes(), &payload)
			if rec.Code != http.StatusRequestEntityTooLarge || payload["code"] != "image_too_large_for_memory" ||
				payload["width"] != float64(7680) || payload["available_mb"] != float64(256) {
				t.Fatalf("%s via %s: %d %s", bomb.name, route.path, rec.Code, rec.Body.String())
			}
			if got, _ := os.ReadFile(route.file); !bytes.Equal(got, existing) {
				t.Fatalf("%s via %s replaced the existing image", bomb.name, route.path)
			}
			if _, err := os.Stat(route.file + ".tmp"); !os.IsNotExist(err) {
				t.Fatalf("%s via %s left a temporary file", bomb.name, route.path)
			}
		}
	}
	if got, _ := os.ReadFile(designerConfig); !bytes.Equal(got, configBefore) {
		t.Fatal("rejected designer upload changed the designer configuration")
	}
}

// Real large images: what fits the budget is stored, what does not is
// rejected before decoding.
func TestLargeRealImagesFollowTheMemoryBudget(t *testing.T) {
	api, _ := imageUploadTestAPI(t)
	handler := api.Handler()
	jpeg4K := realLargeJPEG(t, 3840, 2160) // about 12 MiB to decode
	png4K := realLargePNG(t, 3840, 2160)   // RGBA: about 64 MiB to decode
	target := api.appBackgroundCustomPath()

	withAvailableMemory(t, 180<<20, true) // 512 MB box: 90 MiB budget
	if rec := postImage(t, handler, "/api/admin/background/custom", "background", jpeg4K); rec.Code != http.StatusOK {
		t.Fatalf("4K JPEG on a 512 MB box: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatal(err)
	}
	if rec := postImage(t, handler, "/api/admin/background/custom", "background", png4K); rec.Code != http.StatusOK {
		t.Fatalf("4K RGBA PNG on a 512 MB box: %d %s", rec.Code, rec.Body.String())
	}

	withAvailableMemory(t, 100<<20, true) // busy 512 MB box: 50 MiB budget
	before, _ := os.ReadFile(target)
	if rec := postImage(t, handler, "/api/admin/background/custom", "background", png4K); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("4K RGBA PNG on a busy 512 MB box: %d %s", rec.Code, rec.Body.String())
	}
	if after, _ := os.ReadFile(target); !bytes.Equal(after, before) {
		t.Fatal("rejected upload changed the stored background")
	}
	if rec := postImage(t, handler, "/api/admin/background/custom", "background", jpeg4K); rec.Code != http.StatusOK {
		t.Fatalf("4K JPEG on a busy 512 MB box: %d %s", rec.Code, rec.Body.String())
	}
}
