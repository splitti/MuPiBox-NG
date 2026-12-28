package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"mupibox/internal/store"
)

func TestPinnedCertificateSendsNothingToAnotherOne(t *testing.T) {
	sent := 0
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			sent++
		}
	}))
	defer server.Close()
	fingerprint, err := serverFingerprint(context.Background(), server.URL)
	if err != nil || !fingerprintPattern.MatchString(fingerprint) || fingerprint != certificateFingerprint(server.Certificate().Raw) {
		t.Fatal(fingerprint, err)
	}
	login := nextcloudLogin{password: "secret"}
	login.URL, login.Account = server.URL, "kid"
	try := func(pin string) error {
		login.CertSHA256 = pin
		response, err := nextcloudDo(context.Background(), login, http.MethodGet, "/x", "")
		if err == nil {
			response.Body.Close()
		}
		return err
	}
	wrong := certificateFingerprint([]byte("another"))
	for _, pin := range []string{"", wrong} {
		if err := try(pin); !errors.Is(err, errNextcloudCertificate) || sent != 0 {
			t.Fatal(pin, err, sent)
		}
	}
	if err := try(fingerprint); err != nil || sent != 1 {
		t.Fatal(err, sent)
	}
}

// A renewed certificate is shown again, so the parent can confirm it anew.
func TestRenewedCertificateAsksAgain(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"ocs":{"data":{"id":"kid"}}}`))
	})
	server := httptest.NewTLSServer(handler)
	defer server.Close()
	a := &API{Store: parentalTestSettings(t, store.ParentalControlSettings{})}
	ctx := context.Background()
	in := nextcloudInput{Enabled: true, URL: server.URL, Account: "kid", Password: "secret"}
	if err := a.saveNextcloud(ctx, in); !errors.Is(err, errNextcloudCertificate) {
		t.Fatal(err)
	}
	in.CertSHA256, _ = serverFingerprint(ctx, server.URL)
	if err := a.saveNextcloud(ctx, in); err != nil {
		t.Fatal(err)
	}
	// Saving again with another certificate stored than the server has: the
	// same situation as after a renewal.
	stored, _ := a.Store.LoadGalleryNextcloud()
	stored.CertSHA256 = certificateFingerprint([]byte("the old one"))
	if err := a.Store.SaveGalleryNextcloud(stored); err != nil {
		t.Fatal(err)
	}
	in.CertSHA256, in.Password = "", ""
	if err := a.saveNextcloud(ctx, in); !errors.Is(err, errNextcloudCertificate) {
		t.Fatal("the new certificate is not asked for:", err)
	}
}
