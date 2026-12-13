package discovery

import "testing"

func TestListenPort(t *testing.T) {
	for _, tc := range []struct {
		listen string
		want   int
	}{
		{"127.0.0.1:8090", 8090},
		{"0.0.0.0:8090", 8090},
		{"[::]:18090", 18090},
	} {
		got, err := listenPort(tc.listen)
		if err != nil {
			t.Fatalf("listenPort(%q): %v", tc.listen, err)
		}
		if got != tc.want {
			t.Fatalf("listenPort(%q)=%d want %d", tc.listen, got, tc.want)
		}
	}
}

func TestSafeInstanceName(t *testing.T) {
	if got := safeInstanceName("sample.box"); got != "sample-box" {
		t.Fatalf("safeInstanceName=%q", got)
	}
	if got := safeInstanceName(""); got != "MuPiBox" {
		t.Fatalf("empty safeInstanceName=%q", got)
	}
}
