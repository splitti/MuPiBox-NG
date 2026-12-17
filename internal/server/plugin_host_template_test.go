package server

import (
	"bytes"
	"html/template"
	"strings"
	"testing"
)

func TestPluginHostTemplateEscapesManifestValues(t *testing.T) {
	attack := `"><img src=x onerror=alert(1)>`
	data := pluginHostPageData{AppID: attack, AppName: attack, Entry: attack, Controller: attack, Background: attack, CameraAuto: attack, TouchToken: attack, AssetLease: attack}
	for _, page := range []*template.Template{pluginAppHostTemplate, pluginTouchHostTemplate, pluginAdminHostTemplate} {
		t.Run(page.Name(), func(t *testing.T) {
			var b bytes.Buffer
			if err := page.Execute(&b, data); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(b.String(), attack) || strings.Contains(b.String(), "<img src=x") {
				t.Fatal("unescaped manifest value")
			}
			if !strings.Contains(b.String(), "sandbox=\"allow-scripts\"") {
				t.Fatal("sandbox missing")
			}
		})
	}
}
