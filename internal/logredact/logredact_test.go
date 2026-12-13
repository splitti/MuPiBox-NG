package logredact

import (
	"bytes"
	"testing"
)

func TestLineRedactsCredentialValues(t *testing.T) {
	for in, want := range map[string]string{
		`psk="geheim123"`:                       `psk="***"`,
		`Authorization: Bearer abc.def`:         `Authorization: Bearer ***`,
		`{"access_token":"xyz","expires":3600}`: `{"access_token":"***","expires":3600}`,
		`url?token=abc&x=1`:                     `url?token=***&x=1`,
		`samba password set for mupibox`:        `samba password set for mupibox`,
		`curl -H "bearer eyJhbGciOiJIUzI1"`:     `curl -H "bearer ***"`,
		`Spotify token expired`:                 `Spotify token expired`,
		`update: verifying (running) checksum`:  `update: verifying (running) checksum`,
		// Signed content URLs (audit FINDING-013) keep host and path.
		`Get "https://cdn.example/b.aac?Policy=eyJ&Signature=abc~d&Key-Pair-Id=K2"`: `Get "https://cdn.example/b.aac?Policy=***&Signature=***&Key-Pair-Id=***"`,
		`https://s3/x?X-Amz-Credential=AK%2F1&X-Amz-Signature=f00&limit=10`:         `https://s3/x?X-Amz-Credential=***&X-Amz-Signature=***&limit=10`,
		`callback?code=SplxlOBeZQQYbYS6WxSbIA&state=xyz`:                            `callback?code=***&state=xyz`,
		`HTTP status code: 500`: `HTTP status code: 500`,
	} {
		if got := Line(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestWriterRedactsWholeLines(t *testing.T) {
	var out bytes.Buffer
	w := NewWriter(&out)
	_, _ = w.Write([]byte("first token=abc\nsecond https://x/y?sig="))
	_, _ = w.Write([]byte("s3cr3t done\n"))
	if got, want := out.String(), "first token=***\nsecond https://x/y?sig=*** done\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
