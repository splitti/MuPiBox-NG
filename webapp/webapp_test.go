package webapp

import (
	"crypto/sha512"
	"encoding/base64"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEmbeddedAppIntegrity(t *testing.T) {
	h := Handler()
	read := func(path string) string {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 200 {
			t.Fatal(path, w.Code)
		}
		return w.Body.String()
	}
	index := read("/")
	sw := read("/sw.js")
	for _, file := range []string{"app.js", "app.css"} {
		content := read("/" + file)
		sum := sha512.Sum384([]byte(content))
		if !strings.Contains(index, "sha384-"+base64.StdEncoding.EncodeToString(sum[:])) {
			t.Fatal("SRI mismatch", file)
		}
	}
	if !strings.Contains(index, "app.js?v=24") || !strings.Contains(sw, "app.js?v=24") {
		t.Fatal("inconsistent shell version")
	}
	if !strings.Contains(sw, "!shellURLs.has(url.href)") {
		t.Fatal("API requests must not be cached")
	}
}
