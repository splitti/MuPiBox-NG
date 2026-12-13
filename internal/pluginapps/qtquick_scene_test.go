package pluginapps

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

const validQtScene = `{"sceneVersion":1,"title":"Native Demo","background":"#14385a","elements":[{"type":"text","x":10,"y":10,"width":400,"height":60,"text":"MuPi native"},{"type":"image","x":200,"y":100,"width":160,"height":160,"asset":"art/mupi.png","animateY":{"from":100,"to":130,"durationMs":1000}},{"type":"counter","x":50,"y":270,"width":220,"height":50,"text":"Noten: "},{"type":"button","x":60,"y":340,"width":200,"height":70,"text":"Sammeln","action":"increment"}]}`

func qtArchive(t *testing.T, manifest Manifest, scene string, extras map[string]string) []byte {
	t.Helper()
	buf := new(bytes.Buffer)
	z := zip.NewWriter(buf)
	raw, _ := json.Marshal(manifest)
	files := map[string]string{"manifest.json": string(raw), "scene.json": scene, "art/mupi.png": "image bytes"}
	for name, body := range extras {
		files[name] = body
	}
	for name, body := range files {
		f, e := z.Create(name)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = f.Write([]byte(body)); e != nil {
			t.Fatal(e)
		}
	}
	if e := z.Close(); e != nil {
		t.Fatal(e)
	}
	return buf.Bytes()
}
func qtManifest() Manifest {
	return Manifest{APIVersion: "1", ID: "community.qt-scene", Name: "Native Scene", Version: "0.1.0", Runtime: "qtquick-scene", Entry: "scene.json", Permissions: []string{}}
}

func TestQtQuickSceneInstallAndLifecycle(t *testing.T) {
	m := &Manager{Root: t.TempDir()}
	a := qtManifest()
	data := qtArchive(t, a, validQtScene, nil)
	manifest, e := Inspect(data)
	if e != nil || manifest.Runtime != "qtquick-scene" {
		t.Fatalf("inspect %+v: %v", manifest, e)
	}
	result, e := m.Install(data, nil)
	if e != nil || result.Runtime != "qtquick-scene" {
		t.Fatalf("install %+v: %v", result, e)
	}
	loaded, e := m.Lookup(a.ID)
	if e != nil || loaded.Entry != "scene.json" {
		t.Fatalf("lookup %+v: %v", loaded, e)
	}
	file, e := m.File(a.ID, "scene.json")
	if e != nil {
		t.Fatal(e)
	}
	bytes, e := os.ReadFile(file)
	if e != nil || string(bytes) != validQtScene {
		t.Fatal("scene was not retained")
	}
}
func TestQtQuickSceneRejectActiveContent(t *testing.T) {
	a := qtManifest()
	for _, extra := range []string{"evil.qml", "extra.html", "evil.js", "module.mjs", "a.wasm", "avatar.svg"} {
		t.Run(extra, func(t *testing.T) {
			_, err := Inspect(qtArchive(t, a, validQtScene, map[string]string{extra: "evil"}))
			if err == nil {
				t.Fatal("active code accepted in native scene archive")
			}
		})
	}
	a.Permissions = []string{"camera"}
	if _, err := Inspect(qtArchive(t, a, validQtScene, nil)); err == nil {
		t.Fatal("unsupported native privilege accepted")
	}
	a.Permissions = nil
	a.Entry = "game.qml"
	if _, err := Inspect(qtArchive(t, a, validQtScene, map[string]string{"game.qml": "import QtQuick"})); err == nil {
		t.Fatal("arbitrary QML entry accepted")
	}
}
func TestQtQuickSceneSchemaReject(t *testing.T) {
	okAssets := map[string]bool{"art/mupi.png": true}
	for name, scene := range map[string]string{
		"unknown-property":   strings.Replace(validQtScene, `"sceneVersion":1,`, `"sceneVersion":1,"script":"evil",`, 1),
		"wrong-version":      strings.Replace(validQtScene, `"sceneVersion":1`, `"sceneVersion":2`, 1),
		"bad-command":        strings.Replace(validQtScene, `"action":"increment"`, `"action":"system.exec"`, 1),
		"unsafe-source":      strings.Replace(validQtScene, `"art/mupi.png"`, `"../../etc/passwd"`, 1),
		"unlisted-asset":     strings.Replace(validQtScene, `"art/mupi.png"`, `"art/not-in-package.png"`, 1),
		"javascript-field":   strings.Replace(validQtScene, `"type":"text",`, `"type":"text","onClicked":"Qt.quit()",`, 1),
		"offscreen":          strings.Replace(validQtScene, `"width":400`, `"width":1200`, 1),
		"oversize-animation": strings.Replace(validQtScene, `"durationMs":1000`, `"durationMs":999999`, 1),
		"trailing-data":      validQtScene + ` {}`,
		"no-elements":        `{"sceneVersion":1,"background":"#123456","elements":[]}`,
	} {
		t.Run(name, func(t *testing.T) {
			if err := ValidateQtScene([]byte(scene), okAssets, nil); err == nil {
				t.Fatal("malformed scene accepted")
			}
		})
	}
	if err := ValidateQtScene([]byte(validQtScene), okAssets, nil); err != nil {
		t.Fatal(err)
	}
}

// Cross-repository contract: run with MUPIBOX_QT_SCENE_EXAMPLE pointing at
// the public plugin packer artifact; normal host CI skips the optional file.
func TestQtQuickPublicDemoPackage(t *testing.T) {
	file := os.Getenv("MUPIBOX_QT_SCENE_EXAMPLE")
	if file == "" {
		t.Skip("public example artifact not supplied")
	}
	blob, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	app, err := Inspect(blob)
	if err != nil {
		t.Fatalf("public package rejected by host: %v", err)
	}
	if app.ID != "community.qtquick-scene-demo" || app.Runtime != "qtquick-scene" {
		t.Fatalf("unexpected app: %+v", app)
	}
	manager := &Manager{Root: t.TempDir()}
	installed, err := manager.Install(blob, app.Permissions)
	if err != nil {
		t.Fatalf("public package failed install: %v", err)
	}
	if !installed.Enabled {
		t.Fatal("new native demo unexpectedly disabled")
	}
}

func TestQtSceneSDKActionsRequirePermissionAndExistingAssets(t *testing.T) {
	assets := map[string]bool{"assets/hit.wav": true}
	scene := func(action, asset string) []byte {
		item := map[string]any{"type": "button", "x": 100, "y": 50, "width": 170, "height": 68, "text": "Action", "action": action}
		if asset != "" {
			item["asset"] = asset
		}
		body, _ := json.Marshal(map[string]any{"sceneVersion": 1, "background": "#102539", "elements": []any{item}})
		return body
	}
	for _, test := range []struct {
		action, asset string
		perms         []string
		accepted      bool
	}{
		{"saveScore", "", nil, false}, {"saveScore", "", []string{"storage"}, true},
		{"loadScore", "", []string{"storage"}, true},
		{"playSample", "assets/hit.wav", nil, false},
		{"playSample", "assets/hit.wav", []string{"audio"}, true},
		{"playMusic", "assets/hit.wav", []string{"audio"}, true},
		{"playSample", "assets/hack.js", []string{"audio"}, false},
		{"playSample", "assets/missing.wav", []string{"audio"}, false},
		{"soundLouder", "", nil, false},
		{"soundLouder", "", []string{"audio"}, true},
		{"reset", "assets/hit.wav", nil, false},
		{"exit", "", nil, true},
	} {
		err := ValidateQtScene(scene(test.action, test.asset), assets, test.perms)
		if (err == nil) != test.accepted {
			t.Errorf("action %s asset=%s perms=%v accepted=%t err=%v", test.action, test.asset, test.perms, test.accepted, err)
		}
	}
	a := qtManifest()
	a.Permissions = []string{"storage", "controller", "audio"}
	if _, err := Inspect(qtArchive(t, a, `{"sceneVersion":1,"background":"#102539","elements":[{"type":"button","x":20,"y":40,"width":160,"height":60,"text":"Save","action":"saveScore"}]}`, nil)); err != nil {
		t.Fatalf("valid SDK scene rejected: %v", err)
	}
}

func TestQtQuickSceneSeparateAdminSurface(t *testing.T) {
	a := qtManifest()
	a.Permissions = []string{"storage"}
	a.Admin = &AdminSurface{Entry: "admin/index.html", Capabilities: []string{"settings.read", "settings.write"}}
	extras := map[string]string{"admin/index.html": "<html><script src='app.js'></script></html>", "admin/app.js": "console.log('admin')", "admin/style.css": "body{}"}
	m := &Manager{Root: t.TempDir()}
	if _, err := m.Install(qtArchive(t, a, validQtScene, extras), a.Permissions); err != nil {
		t.Fatal(err)
	}
	app, err := m.Lookup(a.ID)
	if err != nil || app.Admin == nil || app.Admin.Entry != a.Admin.Entry {
		t.Fatalf("admin metadata missing: %v", err)
	}
	for _, name := range []string{"outside.js", "admin/evil.qml", "admin/evil.wasm"} {
		extras[name] = "bad"
		if _, err := Inspect(qtArchive(t, a, validQtScene, extras)); err == nil {
			t.Fatalf("accepted %s", name)
		}
		delete(extras, name)
	}
	extras["admin/art.png"] = "image"
	scene := strings.Replace(validQtScene, "art/mupi.png", "admin/art.png", 1)
	if _, err := Inspect(qtArchive(t, a, scene, extras)); err == nil {
		t.Fatal("scene references admin asset")
	}
	a.Admin.Capabilities = []string{"files.write"}
	if _, err := Inspect(qtArchive(t, a, validQtScene, extras)); err == nil {
		t.Fatal("native scene granted undeclared filesystem scope")
	}
	a.Admin = nil
	if _, err := Inspect(qtArchive(t, a, validQtScene, extras)); err == nil {
		t.Fatal("undeclared admin executable accepted")
	}
}
