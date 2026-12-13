package server

import (
	"bufio"
	"bytes"
	"context"
	"testing"
	"time"
)

func TestCameraPreviewFramingAndModes(t *testing.T) {
	raw := []byte{0xff, 0xd8, 1, 2, 0xff, 0xd9}
	reader := bufio.NewReader(bytes.NewReader(append(append([]byte{0}, raw...), raw...)))
	for i := 0; i < 2; i++ {
		got, err := readCameraJPEG(reader)
		if err != nil || !bytes.Equal(got, raw) {
			t.Fatal(got, err)
		}
	}
	modes := parseCameraModes("Size: Discrete 640x480\nSize: Discrete 1920x1080\nSize: Discrete 640x480\nSize: Discrete 8000x6000")
	if len(modes) != 2 || modes[1] != (cameraSize{1920, 1080}) {
		t.Fatal(modes)
	}
}
func TestCameraPreviewReuseAndRevocation(t *testing.T) {
	old := webcamPreviewRun
	defer func() { webcamPreviewRun = old }()
	started := make(chan struct{}, 2)
	webcamPreviewRun = func(ctx context.Context, id string, size cameraSize, fps int, deliver func([]byte)) error {
		started <- struct{}{}
		deliver([]byte{0xff, 0xd8, 1, 0xff, 0xd9})
		<-ctx.Done()
		return ctx.Err()
	}
	s := touchCameraConsent{sessions: map[string]cameraSession{}}
	s.allow("token", "video0", "app", false)
	defer s.revoke("token")
	session, err := s.nextPreview("token")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err = s.previewFrame(ctx, "token", session); err != nil {
		t.Fatal(err)
	}
	if _, err = s.previewFrame(ctx, "token", session); err != nil {
		t.Fatal(err)
	}
	if len(started) != 1 {
		t.Fatal("duplicate worker")
	}
	s.mu.Lock()
	p := s.sessions["token"].preview
	s.mu.Unlock()
	s.revokeApp("app")
	select {
	case <-p.done:
	case <-time.After(time.Second):
		t.Fatal("worker not cancelled")
	}
	if _, err = s.previewFrame(ctx, "token", session); err == nil {
		t.Fatal("revoked preview accepted")
	}
}

func TestCameraPreviewIdleStopsWorker(t *testing.T) {
	old := webcamPreviewRun
	defer func() { webcamPreviewRun = old }()
	webcamPreviewRun = func(ctx context.Context, id string, size cameraSize, fps int, deliver func([]byte)) error {
		deliver([]byte{0xff, 0xd8, 1, 0xff, 0xd9})
		<-ctx.Done()
		return ctx.Err()
	}
	p := newCameraPreview(context.Background(), "video0", cameraSize{640, 480}, 15)
	defer p.cancel()
	if _, err := p.frame(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-p.done:
	case <-time.After(cameraPreviewIdle + time.Second):
		t.Fatal("idle worker did not stop")
	}
}
