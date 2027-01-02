package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mupibox/internal/store"
)

func identityStore(t *testing.T) *store.Store {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestNewBoxIdentityForACopy(t *testing.T) {
	t.Parallel()
	for name, interrupted := range map[string]bool{"first attempt": false, "after an interruption": true} {
		t.Run(name, func(t *testing.T) {
			db, state, apps := identityStore(t), t.TempDir(), t.TempDir()
			before, err := db.GetOrCreateBoxID()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.CreateAppPairing("Handy", "app-token"); err != nil {
				t.Fatal(err)
			}
			password := "broker-secret"
			raw, _ := json.Marshal(mqttSettings{Host: "broker.example", Port: 8883, Prefix: "mupibox/" + before, ClientID: "mine", Password: &password})
			if err := db.SaveSmartHomeMQTT(string(raw)); err != nil {
				t.Fatal(err)
			}
			if err := db.SaveAdminPasswordHash("keep"); err != nil {
				t.Fatal(err)
			}
			identity := filepath.Join(state, HomeAssistantIdentityDir)
			write := func(path, content string) {
				t.Helper()
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
			}
			write(filepath.Join(identity, "clients.json"), "{}")
			write(filepath.Join(identity, "server-key.pem"), "former key")
			write(filepath.Join(apps, pluginWebDevicesFile), "[]")
			write(filepath.Join(apps, "data", "kept"), "app data")

			if renewed, err := ApplyBoxIdentityRenewal(db, state, apps); renewed || err != nil {
				t.Fatalf("renewed without a request: %v %v", renewed, err)
			}
			write(filepath.Join(state, BoxIdentityRenewalFile), "")
			if interrupted {
				write(filepath.Join(identity+".former", "server-key.pem"), "former key")
			}
			if renewed, err := ApplyBoxIdentityRenewal(db, state, apps); !renewed || err != nil {
				t.Fatalf("renewed %v, %v", renewed, err)
			}
			after, err := db.GetOrCreateBoxID()
			if err != nil || after == before {
				t.Fatalf("box ID %q, before %q, %v", after, before, err)
			}
			if _, ok, _ := db.AuthenticateAppTokenScope("app-token"); ok {
				t.Error("the app of the original still has access")
			}
			c, err := (&API{Store: db}).mqttConfig()
			if err != nil || c.Prefix != "mupibox/"+after || c.ClientID != "mine" || c.Password == nil || *c.Password != password {
				t.Errorf("mqtt %+v, %v", c, err)
			}
			if _, protected, _ := db.LoadAdminPasswordHash(); !protected {
				t.Error("the Admin password is gone")
			}
			for _, gone := range []string{identity, identity + ".former", filepath.Join(apps, pluginWebDevicesFile), filepath.Join(state, BoxIdentityRenewalFile)} {
				if _, err := os.Lstat(gone); !os.IsNotExist(err) {
					t.Errorf("%s is still there: %v", gone, err)
				}
			}
			if _, err := os.Stat(filepath.Join(apps, "data", "kept")); err != nil {
				t.Error(err)
			}
			if renewed, err := ApplyBoxIdentityRenewal(db, state, apps); renewed || err != nil {
				t.Fatalf("renewed again: %v %v", renewed, err)
			}
			if again, _ := db.GetOrCreateBoxID(); again != after {
				t.Fatal("the next start changed the box ID again")
			}
		})
	}
}

func TestNewBoxIdentityKeepsAChosenMQTTPrefix(t *testing.T) {
	t.Parallel()
	db, state := identityStore(t), t.TempDir()
	raw := `{"host":"broker.example","prefix":"home/box","unknown":1}`
	if err := db.SaveSmartHomeMQTT(raw); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, BoxIdentityRenewalFile), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if renewed, err := ApplyBoxIdentityRenewal(db, state, t.TempDir()); !renewed || err != nil {
		t.Fatalf("renewed %v, %v", renewed, err)
	}
	if got, _, _ := db.LoadSmartHomeMQTT(); got != raw {
		t.Fatalf("mqtt settings changed: %s", got)
	}
}

func TestNewBoxIdentityNeedsTheAdmin(t *testing.T) {
	t.Parallel()
	db, state := identityStore(t), t.TempDir()
	handler := (&API{Store: db, SplashStateDir: state}).Handler()
	call := func(path, body, token string, cookie *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	const route = "/api/admin/system/identity"
	if got := call(route, "", "", nil).Code; got != http.StatusConflict {
		t.Fatalf("without an Admin password: %d", got)
	}
	hash, err := hashAdminPassword("a-safe-password1")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SaveAdminPasswordHash(hash); err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateScopedAppPairing("Handy", "app-token", "parent"); err != nil {
		t.Fatal(err)
	}
	if got := call(route, "", "", nil).Code; got != http.StatusUnauthorized {
		t.Fatalf("without a session: %d", got)
	}
	if got := call(route, "", "app-token", nil).Code; got != http.StatusForbidden {
		t.Fatalf("with an app token: %d", got)
	}
	request := filepath.Join(state, BoxIdentityRenewalFile)
	if _, err := os.Lstat(request); !os.IsNotExist(err) {
		t.Fatalf("a refused call left a request: %v", err)
	}
	login := call("/api/admin/login", `{"password":"a-safe-password1"}`, "", nil)
	if cookies := login.Result().Cookies(); len(cookies) != 1 || call(route, "", "", cookies[0]).Code != http.StatusAccepted {
		t.Fatalf("with a session: login %d", login.Code)
	}
	if _, err := os.Lstat(request); err != nil {
		t.Fatal(err)
	}
}
