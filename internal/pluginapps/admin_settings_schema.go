package pluginapps

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"
)

// AdminSettingsSpec describes text-only forms. No app-supplied HTML or JS
// runs in the authenticated administrator document.
type AdminSettingsSpec struct {
	Title       string               `json:"title,omitempty"`
	Description string               `json:"description,omitempty"`
	Fields      []AdminSettingsField `json:"fields"`
}
type AdminSettingsField struct {
	Key       string                `json:"key"`
	Label     string                `json:"label"`
	Help      string                `json:"help,omitempty"`
	Group     string                `json:"group,omitempty"`
	Type      string                `json:"type"`
	Default   json.RawMessage       `json:"default"`
	MinLength *int                  `json:"minLength,omitempty"`
	MaxLength *int                  `json:"maxLength,omitempty"`
	Min       *int                  `json:"min,omitempty"`
	Max       *int                  `json:"max,omitempty"`
	Options   []AdminSettingsOption `json:"options,omitempty"`
}
type AdminSettingsOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}


// Reject unknown nested schema properties at the host trust boundary.
// This must not depend solely on the public Python package validator.
func decodeAdminSchemaObject(data []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil { return fmt.Errorf("adminSettings: %w", err) }
	if err := decoder.Decode(new(any)); err != io.EOF { return errors.New("adminSettings: trailing JSON") }
	return nil
}

func (s *AdminSettingsSpec) UnmarshalJSON(data []byte) error {
	type plain AdminSettingsSpec
	var decoded plain
	if err := decodeAdminSchemaObject(data, &decoded); err != nil { return err }
	*s = AdminSettingsSpec(decoded)
	return nil
}
func (f *AdminSettingsField) UnmarshalJSON(data []byte) error {
	type plain AdminSettingsField
	var decoded plain
	if err := decodeAdminSchemaObject(data, &decoded); err != nil { return err }
	*f = AdminSettingsField(decoded)
	return nil
}
func (o *AdminSettingsOption) UnmarshalJSON(data []byte) error {
	type plain AdminSettingsOption
	var decoded plain
	if err := decodeAdminSchemaObject(data, &decoded); err != nil { return err }
	*o = AdminSettingsOption(decoded)
	return nil
}

var adminSettingKey = regexp.MustCompile("^[a-z][A-Za-z0-9_]{0,39}$")

func forbiddenAdminSecretSetting(key string) bool {
	lower := strings.ToLower(key)
	for _, part := range []string{"token", "secret", "password", "passwd", "apikey", "privatekey", "credential", "oauth", "jwt"} {
		if strings.Contains(lower, part) { return true }
	}
	return false
}

func ValidateAdminSettingsSpec(spec *AdminSettingsSpec) error {
	if spec == nil { return nil }
	if len(spec.Title) > 100 || len(spec.Description) > 500 ||
		!utf8.ValidString(spec.Title) || !utf8.ValidString(spec.Description) ||
		len(spec.Fields) < 1 || len(spec.Fields) > 32 {
		return errors.New("adminSettings: title/description or fields invalid (1..32)")
	}
	seen := make(map[string]bool, len(spec.Fields))
	for _, f := range spec.Fields {
		if forbiddenAdminSecretSetting(f.Key) {
			return fmt.Errorf("adminSettings: credential-like field %q must use a trusted host provider", f.Key)
		}
		if !adminSettingKey.MatchString(f.Key) || seen[f.Key] ||
			len(f.Label) < 1 || len(f.Label) > 100 || !utf8.ValidString(f.Label) ||
			len(f.Help) > 300 || !utf8.ValidString(f.Help) ||
			len(f.Group) > 80 || !utf8.ValidString(f.Group) {
			return fmt.Errorf("adminSettings: invalid/duplicate field %q", f.Key)
		}
		seen[f.Key] = true
		if len(f.Default) == 0 || len(f.Default) > 2048 {
			return fmt.Errorf("adminSettings: default missing or oversized for %q", f.Key)
		}
		if f.Type != "boolean" && f.Type != "string" && f.Type != "integer" && f.Type != "select" {
			return fmt.Errorf("adminSettings: unsupported type %q", f.Type)
		}
		if f.Type != "string" && (f.MinLength != nil || f.MaxLength != nil) ||
			f.Type != "integer" && (f.Min != nil || f.Max != nil) ||
			f.Type != "select" && len(f.Options) > 0 {
			return fmt.Errorf("adminSettings: inappropriate constraints for %q", f.Key)
		}
		if f.Type == "string" {
			min, max := 0, 200
			if f.MinLength != nil { min = *f.MinLength }
			if f.MaxLength != nil { max = *f.MaxLength }
			if min < 0 || max < 1 || max > 200 || min > max {
				return fmt.Errorf("adminSettings: invalid string limits for %q", f.Key)
			}
		}
		if f.Type == "integer" {
			min, max := -1000000, 1000000
			if f.Min != nil { min = *f.Min }
			if f.Max != nil { max = *f.Max }
			if min < -1000000 || max > 1000000 || min > max {
				return fmt.Errorf("adminSettings: invalid numeric limits for %q", f.Key)
			}
		}
		if f.Type == "select" {
			if len(f.Options) < 2 || len(f.Options) > 30 {
				return fmt.Errorf("adminSettings: select %q needs 2..30 options", f.Key)
			}
			opts := map[string]bool{}
			for _, option := range f.Options {
				if len(option.Value) == 0 || len(option.Value) > 100 ||
					len(option.Label) == 0 || len(option.Label) > 100 ||
					!utf8.ValidString(option.Value) || !utf8.ValidString(option.Label) ||
					opts[option.Value] {
					return fmt.Errorf("adminSettings: invalid option for %q", f.Key)
				}
				opts[option.Value] = true
			}
		}
		if err := validateAdminSettingValue(f, f.Default); err != nil {
			return fmt.Errorf("adminSettings: invalid default for %q: %w", f.Key, err)
		}
	}
	return nil
}

func validateAdminSettingValue(f AdminSettingsField, raw json.RawMessage) error {
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return errors.New("missing/null")
	}
	switch f.Type {
	case "boolean":
		var v bool
		if json.Unmarshal(raw, &v) != nil { return errors.New("boolean required") }
	case "string", "select":
		var v string
		if json.Unmarshal(raw, &v) != nil { return errors.New("string required") }
		if f.Type == "select" {
			for _, option := range f.Options { if v == option.Value { return nil } }
			return errors.New("unknown selection")
		}
		min, max := 0, 200
		if f.MinLength != nil { min = *f.MinLength }
		if f.MaxLength != nil { max = *f.MaxLength }
		n := utf8.RuneCountInString(v)
		if !utf8.ValidString(v) || n < min || n > max { return errors.New("invalid string length") }
	case "integer":
		var v int64
		if json.Unmarshal(raw, &v) != nil { return errors.New("integer required") }
		min, max := int64(-1000000), int64(1000000)
		if f.Min != nil { min = int64(*f.Min) }
		if f.Max != nil { max = int64(*f.Max) }
		if v < min || v > max { return errors.New("out of range") }
	default:
		return errors.New("unsupported type")
	}
	return nil
}

func ValidateAdminSettingsValue(spec *AdminSettingsSpec, values map[string]json.RawMessage) error {
	if spec == nil { return nil }
	byKey := make(map[string]AdminSettingsField, len(spec.Fields))
	for _, f := range spec.Fields { byKey[f.Key] = f }
	for key, raw := range values {
		f, ok := byKey[key]
		if !ok { return fmt.Errorf("adminSettings: undeclared setting %q", key) }
		if err := validateAdminSettingValue(f, raw); err != nil {
			return fmt.Errorf("adminSettings: %s: %w", key, err)
		}
	}
	return nil
}

// Include manifest defaults in read-only app config. When a legacy setting
// is no longer declared or becomes invalid, do not expose it to the app.
func EffectiveAdminSettingsValue(spec *AdminSettingsSpec, raw []byte) (json.RawMessage, error) {
	if spec == nil { return json.RawMessage(raw), nil }
	var saved map[string]json.RawMessage
	if err := json.Unmarshal(raw, &saved); err != nil { return nil, err }
	result := make(map[string]json.RawMessage, len(spec.Fields))
	for _, f := range spec.Fields {
		result[f.Key] = f.Default
		if value, ok := saved[f.Key]; ok && validateAdminSettingValue(f, value) == nil {
			result[f.Key] = value
		}
	}
	encoded, err := json.Marshal(result)
	return encoded, err
}
