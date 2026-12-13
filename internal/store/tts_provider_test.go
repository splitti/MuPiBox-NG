package store

import "testing"

func TestTTSProviderAPIKeyLifecycle(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	if _, ok, err := s.LoadTTSProviderAPIKey("azure"); err != nil || ok {
		t.Fatalf("unexpected initial key state: ok=%v err=%v", ok, err)
	}
	if err := s.SaveTTSProviderAPIKey("azure", "  top-secret  "); err != nil {
		t.Fatal(err)
	}
	key, ok, err := s.LoadTTSProviderAPIKey("azure")
	if err != nil || !ok || key != "top-secret" {
		t.Fatalf("unexpected saved key: key=%q ok=%v err=%v", key, ok, err)
	}
	if err := s.SaveTTSProviderAPIKey("azure", ""); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.LoadTTSProviderAPIKey("azure"); err != nil || ok {
		t.Fatalf("empty save should remove key: ok=%v err=%v", ok, err)
	}
	for _, provider := range []string{"", "unknown", "../azure", "google-cloud"} {
		if err := s.SaveTTSProviderAPIKey(provider, "x"); err == nil {
			t.Fatalf("unsupported API-key provider %q accepted", provider)
		}
	}
}

func TestTTSProviderServiceAccountLifecycle(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	if _, ok, err := s.LoadTTSProviderServiceAccount("google-cloud"); err != nil || ok {
		t.Fatalf("unexpected initial service-account state: ok=%v err=%v", ok, err)
	}
	const raw = `{"type":"service_account","project_id":"mupibox-test"}`
	if err := s.SaveTTSProviderServiceAccount("google-cloud", raw); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.LoadTTSProviderServiceAccount("google-cloud")
	if err != nil || !ok || got != raw {
		t.Fatalf("unexpected saved service account: got=%q ok=%v err=%v", got, ok, err)
	}
	if err := s.SaveTTSProviderServiceAccount("google-cloud", ""); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.LoadTTSProviderServiceAccount("google-cloud"); err != nil || ok {
		t.Fatalf("empty save should remove service account: ok=%v err=%v", ok, err)
	}
	for _, provider := range []string{"", "azure", "unknown"} {
		if err := s.SaveTTSProviderServiceAccount(provider, "x"); err == nil {
			t.Fatalf("unsupported service-account provider %q accepted", provider)
		}
	}
}
