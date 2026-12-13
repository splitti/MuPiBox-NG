package pluginapps

import (
	"encoding/json"
	"strings"
	"testing"
)

func testSettingsSpec() *AdminSettingsSpec {
	return &AdminSettingsSpec{
		Title: "Einstellungen",
		Fields: []AdminSettingsField{
			{Key: "autoplay", Label: "Automatisch starten", Type: "boolean", Default: json.RawMessage("false")},
			{Key: "label", Label: "Bezeichnung", Type: "string", Default: json.RawMessage(`"MuPi"`)},
			{Key: "count", Label: "Anzahl", Type: "integer", Default: json.RawMessage("3")},
			{Key: "mode", Label: "Modus", Type: "select", Default: json.RawMessage(`"normal"`), Options: []AdminSettingsOption{{Value: "normal", Label: "Normal"}, {Value: "quiet", Label: "Leise"}}},
		},
	}
}

func TestAdminSettingsSpecValidated(t *testing.T) {
	s := testSettingsSpec()
	if err := ValidateAdminSettingsSpec(s); err != nil { t.Fatal(err) }
	for name, value := range map[string]string{
		"unknown": `{"admin":true}`,
		"badboolean": `{"autoplay":"yes"}`,
		"float": `{"count":1.5}`,
		"badchoice": `{"mode":"malicious"}`,
		"object": `{"label":{"unsafe":true}}`,
	} {
		t.Run(name, func(t *testing.T) {
			var m map[string]json.RawMessage
			if err := json.Unmarshal([]byte(value), &m); err != nil { t.Fatal(err) }
			if err := ValidateAdminSettingsValue(s, m); err == nil { t.Fatal("invalid value accepted") }
		})
	}
	for _, mutate := range []func(*AdminSettingsSpec){
		func(s *AdminSettingsSpec) { s.Fields[1].Key = s.Fields[0].Key },
		func(s *AdminSettingsSpec) { s.Fields[0].Type = "password" },
		func(s *AdminSettingsSpec) { s.Fields[1].Key = "spotifyRefreshToken" },
		func(s *AdminSettingsSpec) { s.Fields[0].Default = json.RawMessage(`"wrong"`) },
		func(s *AdminSettingsSpec) { s.Fields[2].Max = func() *int { x:=1; return &x }() },
		func(s *AdminSettingsSpec) { s.Fields[3].Options[0].Value = "quiet" },
		func(s *AdminSettingsSpec) { s.Fields[1].Help = strings.Repeat("x", 301) },
	} {
		x := testSettingsSpec()
		mutate(x)
		if err := ValidateAdminSettingsSpec(x); err == nil { t.Fatal("invalid schema accepted") }
	}
}

func TestDeclarativeAdminSettingsPersistenceAndDefaults(t *testing.T) {
	a := validSample()
	a.Permissions = []string{"storage"}
	a.AdminSettings = testSettingsSpec()
	m := &Manager{Root: t.TempDir()}
	if _, err := m.Install(sampleArchive(t, a, nil), a.Permissions); err != nil { t.Fatal(err) }
	value, revision, err := m.AppAdminSettingsGet(a.ID)
	if err != nil { t.Fatal(err) }
	if !strings.Contains(string(value), `"mode":"normal"`) { t.Fatalf("missing defaults: %s", value) }
	if _, err := m.AppAdminSettingsSet(a.ID, []byte(`{"count":7,"mode":"quiet"}`), revision); err != nil { t.Fatal(err) }
	value, _, err = m.AppAdminSettingsGet(a.ID)
	if err != nil || !strings.Contains(string(value), `"mode":"quiet"`) { t.Fatalf("saved: %s, err=%v", value, err) }
	_, rev, err := m.AppAdminSettingsGet(a.ID)
	if err != nil { t.Fatal(err) }
	if _, err := m.AppAdminSettingsSet(a.ID, []byte(`{"secret":"no"}`), rev); err == nil { t.Fatal("undeclared value persisted") }
	if _, err := m.AppAdminSettingsSet(a.ID, []byte(`{"count":1000001}`), rev); err == nil { t.Fatal("out-of-range value persisted") }
}


func TestAdminSettingsUnmarshalRejectsExecutableOrUnknownFields(t *testing.T) {
	for _, invalid := range []string{
		`{"apiVersion":"1","adminSettings":{"fields":[{"key":"demo","label":"Test","type":"boolean","default":true,"html":"<script>oops</script>"}]}}`,
		`{"apiVersion":"1","adminSettings":{"fields":[{"key":"demo","label":"Test","type":"select","default":"yes","options":[{"value":"yes","label":"Yes","js":"alert(1)"},{"value":"no","label":"No"}]}]}}`,
	} {
		var manifest Manifest
		if err := json.Unmarshal([]byte(invalid), &manifest); err == nil {
			t.Fatal("unknown or executable adminSettings schema keys accepted")
		}
	}
}
