package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestRetroSkinRoutes(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "skin")
	t.Setenv("MUPIBOX_RETRO_SKIN_DIR", dir)
	if err := os.MkdirAll(dir, 0750); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{"main.bmp": "BM-main", "secret.bmp": "x",
		"skin.json": `{"name":"a","version":1,"files":{"main.bmp":[275,116]}}`} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0640); err != nil {
			t.Fatal(err)
		}
	}
	mux := http.NewServeMux()
	(&API{}).registerRetroSkinRoutes(mux)
	status := func(method, path string) int {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, path, nil))
		return w.Code
	}
	if got := status("GET", "/api/retro-skin/files/main.bmp"); got != 200 {
		t.Fatalf("listed bitmap: %d", got)
	}
	for _, name := range []string{"secret.bmp", "skin.json", "..%2Fskin.json", "cbuttons.bmp"} {
		if got := status("GET", "/api/retro-skin/files/"+name); got != 404 {
			t.Fatalf("%s: %d", name, got)
		}
	}
	for _, method := range []string{"POST", "DELETE"} {
		if got := status(method, "/api/admin/retro-skin"); got < 400 {
			t.Fatalf("%s without sign-in: %d", method, got)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "main.bmp")); err != nil {
		t.Fatal("the skin was removed without sign-in")
	}
}
