package store

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func BenchmarkLoadBoxSettings(b *testing.B) {
	db, _ := Open(b.TempDir() + "/x.db")
	defer db.Close()
	if _, err := db.EnsureBoxSettings(BoxSettings{Audio: AudioSettings{StartupVolume: 30, MaxVolume: 60}, Language: "de", AdminLanguage: "en", TTS: TTSSettings{Language: "de"}, Display: DisplaySettings{Brightness: 80}, Theme: "modern-dark"}); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := db.LoadBoxSettings(); err != nil {
			b.Fatal(err)
		}
	}
}

func TestLoadBoxSettingsCacheSeesSavesAndReturnsIndependentCopies(t *testing.T) {
	db, err := Open(t.TempDir() + "/x.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	base := BoxSettings{Audio: AudioSettings{StartupVolume: 30, MaxVolume: 60}, Language: "de", AdminLanguage: "en", TTS: TTSSettings{Language: "de"}, Display: DisplaySettings{Brightness: 80}, Theme: "modern-dark"}
	if _, err := db.EnsureBoxSettings(base); err != nil {
		t.Fatal(err)
	}
	first, _, _ := db.LoadBoxSettings()
	first.Theme = "mutated-by-caller"
	second, _, _ := db.LoadBoxSettings()
	if second.Theme != "modern-dark" {
		t.Fatalf("cache leaked a caller mutation: %q", second.Theme)
	}
	second.Theme = "tron"
	if err := db.SaveBoxSettings(second); err != nil {
		t.Fatal(err)
	}
	third, _, _ := db.LoadBoxSettings()
	if third.Theme != "tron" {
		t.Fatalf("Load after Save returned stale settings: %q", third.Theme)
	}
}

func TestCloneBoxSettingsCopiesTheNightPlace(t *testing.T) {
	settings := BoxSettings{Display: DisplaySettings{NightPlace: &NightPlace{Name: "Beispielstadt", Latitude: 50}}}
	clone := cloneBoxSettings(settings)
	clone.Display.NightPlace.Latitude = 10
	if settings.Display.NightPlace.Latitude != 50 || clone.Display.NightPlace.Name != "Beispielstadt" {
		t.Fatal(settings.Display.NightPlace, clone.Display.NightPlace)
	}
}

// TestBoxSettingsStayCloneable guards cloneBoxSettings: an unsupported pointer, interface,
// func, channel or unexported field would be copied shallowly and so shared
// between the cache and every caller.
func TestBoxSettingsStayCloneable(t *testing.T) {
	var walk func(reflect.Type, string)
	walk = func(typ reflect.Type, path string) {
		switch typ.Kind() {
		case reflect.Pointer:
			if path != "BoxSettings.Services.CommunityApps" && path != "BoxSettings.Display.NightPlace" {
				t.Errorf("unexpected settings pointer %s", path)
				return
			}
			walk(typ.Elem(), path+"*")
		case reflect.Interface, reflect.Func, reflect.Chan, reflect.UnsafePointer:
			t.Errorf("%s is a %s; cloneBoxSettings would share it with the cache", path, typ.Kind())
		case reflect.Struct:
			for i := 0; i < typ.NumField(); i++ {
				field := typ.Field(i)
				if !field.IsExported() {
					t.Errorf("%s.%s is unexported; cloneBoxSettings cannot copy it", path, field.Name)
				}
				walk(field.Type, path+"."+field.Name)
			}
		case reflect.Map:
			if typ.Key().Kind() != reflect.String {
				t.Errorf("%s has %s keys; only string keys are copied safely", path, typ.Key())
			}
			walk(typ.Elem(), path+"[key]")
		case reflect.Slice, reflect.Array:
			walk(typ.Elem(), path+"[]")
		}
	}
	walk(reflect.TypeOf(BoxSettings{}), "BoxSettings")
}

// fillValue sets every field reachable from v to a non-zero value, including
// two elements in every slice and map, so the clone tests cover each nested
// container without listing them (new fields are covered automatically).
func fillValue(v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		fillValue(v.Elem())
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			fillValue(v.Field(i))
		}
	case reflect.Array:
		for i := 0; i < v.Len(); i++ {
			fillValue(v.Index(i))
		}
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 2, 2))
		for i := 0; i < 2; i++ {
			fillValue(v.Index(i))
		}
	case reflect.Map:
		v.Set(reflect.MakeMap(v.Type()))
		for _, key := range []string{"a", "b"} {
			elem := reflect.New(v.Type().Elem()).Elem()
			fillValue(elem)
			v.SetMapIndex(reflect.ValueOf(key).Convert(v.Type().Key()), elem)
		}
	case reflect.String:
		v.SetString("x")
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(7)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(7)
	case reflect.Float32, reflect.Float64:
		v.SetFloat(1.5)
	}
}

// mutateValue changes every element reachable from v in place, the way a
// careless caller could: slice elements and map values are rewritten and
// every map gains a key.
func mutateValue(v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer:
		if !v.IsNil() {
			mutateValue(v.Elem())
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			mutateValue(v.Field(i))
		}
	case reflect.Array, reflect.Slice:
		for i := 0; i < v.Len(); i++ {
			mutateValue(v.Index(i))
		}
	case reflect.Map:
		for _, key := range v.MapKeys() {
			elem := reflect.New(v.Type().Elem()).Elem()
			elem.Set(v.MapIndex(key))
			mutateValue(elem)
			v.SetMapIndex(key, elem)
		}
		v.SetMapIndex(reflect.ValueOf("added").Convert(v.Type().Key()), reflect.New(v.Type().Elem()).Elem())
	case reflect.String:
		v.SetString("mutated")
	case reflect.Bool:
		v.SetBool(!v.Bool())
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(v.Int() + 1)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(v.Uint() + 1)
	case reflect.Float32, reflect.Float64:
		v.SetFloat(v.Float() + 1)
	}
}

func TestLoadBoxSettingsNeverSharesNestedContainers(t *testing.T) {
	db, err := Open(t.TempDir() + "/x.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// Prime the cache directly with an independently built value: the filled
	// value is not a valid setting, only a shape with every container
	// populated, and want must not share any container with it.
	var want, primed BoxSettings
	fillValue(reflect.ValueOf(&want).Elem())
	fillValue(reflect.ValueOf(&primed).Elem())
	db.boxSettingsMu.Lock()
	db.boxSettings, db.boxSettingsOK = primed, true
	db.boxSettingsMu.Unlock()

	for round := 0; round < 2; round++ {
		got, ok, err := db.LoadBoxSettings()
		if err != nil || !ok {
			t.Fatalf("round %d: ok=%v err=%v", round, ok, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("round %d: cached settings changed after a caller mutated its copy", round)
		}
		mutateValue(reflect.ValueOf(&got).Elem())
	}
}

func TestCloneBoxSettingsKeepsNilAndEmptyContainers(t *testing.T) {
	v := BoxSettings{}
	v.WiFi.DisabledInterfaces = []string{}
	v.Bluetooth.DeviceNames = map[string]string{}
	got := cloneBoxSettings(v)
	if got.WiFi.DisabledInterfaces == nil || got.Bluetooth.DeviceNames == nil {
		t.Fatal("empty containers became nil")
	}
	if got.ParentalControl.BlockedProviders != nil || got.WiFi.Profiles != nil {
		t.Fatal("nil containers became empty")
	}
	if !reflect.DeepEqual(got, v) {
		t.Fatal("clone differs from the original")
	}
}

func TestLoadBoxSettingsMatchesAFreshDecode(t *testing.T) {
	db, err := Open(t.TempDir() + "/x.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	base := BoxSettings{Audio: AudioSettings{StartupVolume: 30, MaxVolume: 60}, Language: "de", AdminLanguage: "en", TTS: TTSSettings{Language: "de"}, Display: DisplaySettings{Brightness: 80}, Theme: "modern-dark"}
	base.Bluetooth.DeviceNames = map[string]string{"AA:BB:CC:DD:EE:FF": "Box"}
	base.Display.NightWindows = []DisplayNightWindow{{Enabled: true, Weekdays: []string{"mon"}, Start: "19:00", End: "07:00"}}
	if _, err := db.EnsureBoxSettings(base); err != nil {
		t.Fatal(err)
	}
	cached, _, err := db.LoadBoxSettings() // fills the cache
	if err != nil {
		t.Fatal(err)
	}
	cached, _, _ = db.LoadBoxSettings() // served from the cache
	var raw string
	if err := db.db.QueryRow(`SELECT value FROM settings WHERE key='box.settings'`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var fresh BoxSettings
	if err := json.Unmarshal([]byte(raw), &fresh); err != nil {
		t.Fatal(err)
	}
	normalizeBoxSettings(&fresh)
	if !reflect.DeepEqual(cached, fresh) {
		t.Fatalf("cached settings differ from a fresh decode\ncached: %+v\nfresh:  %+v", cached, fresh)
	}
}

func TestLoadBoxSettingsConcurrentWithSaves(t *testing.T) {
	db, err := Open(t.TempDir() + "/x.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	base := BoxSettings{Audio: AudioSettings{StartupVolume: 30, MaxVolume: 60}, Language: "de", AdminLanguage: "en", TTS: TTSSettings{Language: "de"}, Display: DisplaySettings{Brightness: 80}, Theme: "modern-dark"}
	base.Bluetooth.DeviceNames = map[string]string{"AA:BB:CC:DD:EE:FF": "Box"}
	if _, err := db.EnsureBoxSettings(base); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				v, _, err := db.LoadBoxSettings()
				if err != nil {
					t.Error(err)
					return
				}
				v.Bluetooth.DeviceNames["AA:BB:CC:DD:EE:FF"] = "changed by a reader"
				v.Display.NightWindows = append(v.Display.NightWindows, DisplayNightWindow{})
			}
		}()
	}
	for i := 0; i < 20; i++ {
		v, _, err := db.LoadBoxSettings()
		if err != nil {
			t.Fatal(err)
		}
		v.Display.Brightness = 50 + i
		if err := db.SaveBoxSettings(v); err != nil {
			t.Fatal(err)
		}
	}
	wg.Wait()
	final, _, _ := db.LoadBoxSettings()
	if final.Display.Brightness != 69 || final.Bluetooth.DeviceNames["AA:BB:CC:DD:EE:FF"] != "Box" {
		t.Fatalf("final settings: brightness=%d name=%q", final.Display.Brightness, final.Bluetooth.DeviceNames["AA:BB:CC:DD:EE:FF"])
	}
}

func TestChangeCountTracksWritesNotReads(t *testing.T) {
	db, err := Open(t.TempDir() + "/x.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	base := BoxSettings{Audio: AudioSettings{StartupVolume: 30, MaxVolume: 60}, Language: "de", AdminLanguage: "en", TTS: TTSSettings{Language: "de"}, Display: DisplaySettings{Brightness: 80}, Theme: "modern-dark"}
	if _, err := db.EnsureBoxSettings(base); err != nil {
		t.Fatal(err)
	}
	before, err := db.ChangeCount()
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.LoadBoxSettings(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.LoadNavigation(); err != nil {
		t.Fatal(err)
	}
	if after, _ := db.ChangeCount(); after != before {
		t.Fatalf("reads changed the count: %d -> %d", before, after)
	}
	base.Theme = "tron"
	if err := db.SaveBoxSettings(base); err != nil {
		t.Fatal(err)
	}
	if after, _ := db.ChangeCount(); after == before {
		t.Fatal("a settings save did not change the count")
	}
}

func TestBluetoothPairIsValidatedAndEndsWithItsTarget(t *testing.T) {
	const a, b = "AA:BB:CC:DD:EE:01", "AA:BB:CC:DD:EE:02"
	db, err := Open(filepath.Join(t.TempDir(), "box.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	settings, err := db.EnsureBoxSettings(BoxSettings{Language: "de", AdminLanguage: "de", Theme: "modern-dark",
		Audio: AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: DisplaySettings{Brightness: 100}})
	if err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][]string{{a}, {a, a}, {a, strings.ToLower(a)}, {a, "x"}, {a, b, a}} {
		settings.Output = OutputSettings{TargetID: "local", BluetoothPair: pair}
		if db.SaveBoxSettings(settings) == nil {
			t.Errorf("accepted %v", pair)
		}
	}
	for target, partner := range map[string]string{"bluetooth:" + a: b, "bluetooth:" + b: "", "local": ""} {
		settings.Output = OutputSettings{TargetID: target, BluetoothPair: []string{" " + strings.ToLower(a), b}, BluetoothPairActive: true}
		if err := db.SaveBoxSettings(settings); err != nil {
			t.Fatal(err)
		}
		saved, _, err := db.LoadBoxSettings()
		if err != nil || saved.Output.BluetoothPartner() != partner || saved.Output.BluetoothPairActive != (partner != "") || saved.Output.BluetoothPair[0] != a {
			t.Errorf("%s: %+v, %v", target, saved.Output, err)
		}
	}
}
