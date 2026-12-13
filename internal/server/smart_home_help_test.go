package server

import (
	"strings"
	"testing"
	"unicode/utf16"
)

func TestSmartHomeHelpCategories(t *testing.T) {
	all := func(string) bool { return true }
	for _, de := range []bool{false, true} {
		help := smartCommandHelp(all, de)
		if len(utf16.Encode([]rune(help))) > 4096 {
			t.Fatal("Telegram help too long")
		}
		for _, needle := range []string{"/help player", "/help fotos", "/help spotify", "/confirm", "/cancel", "/photoextend"} {
			if !strings.Contains(help, needle) {
				t.Fatal(needle)
			}
		}
		detail := smartHelpText(all, de, "/help extend")
		if !strings.Contains(detail, "/extend 30") || strings.Contains(detail, "/gameextend") {
			t.Fatal(detail)
		}
	}
	c := telegramSettings{Control: true}
	if s := smartHelpText(c.allows, true, "/help fotos"); strings.Contains(s, "/photoextend") {
		t.Fatal(s)
	}
	if s := smartHelpText(c.allows, true, "/help player"); !strings.Contains(s, "/pause") || strings.Contains(s, "/shutdown") {
		t.Fatal(s)
	}
}
