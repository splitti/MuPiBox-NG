package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Expert mode is a box preference, off by default. Technical pages
// are hidden in both sidebar and right-hand settings tiles, search, dashboard
// shortcuts and deep links; switching modes refreshes those views immediately.
func TestAdminExpertModeWiring(t *testing.T) {
	root := filepath.Join("..", "..", "webui", "static", "admin")
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	js := read("admin.js")
	for _, part := range []string{
		"const ADMIN_EXPERT_KEY='mupibox-admin-expert'",
		"'providers/music-assistant','providers/sendspin','tts/cache','hardware/fan','system/display','system/performance','system/terminal','maintenance/logs'",
		"localStorage.getItem(ADMIN_EXPERT_KEY)==='1'",
		"function adminRouteShown(route,_view,_subview=''){",
		"return !adminRouteBlocked(route.view,route.subview)",
		// one policy: developer-only routes (audit E6) or expert routes outside expert mode
		"function adminRouteBlocked(view,subview=''){return adminBuildHiddenRoute(view,subview)||(!adminExpertMode()&&adminExpertRoute(view,subview))}",
		"if(view==='settings'&&typeof renderAdminSettingsLanding==='function')renderAdminSettingsLanding(subview);",
		"if(!document.querySelector('[data-admin-view=\"'+view+'\"]')||!adminRouteShown({view,subview}))return;",
		"if(adminRouteBlocked(view,selected)){",
		"if(adminRouteBlocked(name,requestedSubview)){",
		// mobile menu
		"adminRouteShown(route,current.view,current.subview)",
		"root.append(adminExpertToggle());",
		// group bar
		"if(!adminRouteShown(route,view,subview))return;",
		// tabs and overview cards
		"button.hidden=!adminRouteShown({view,subview:button.dataset.subview},view,selected)",
		"card.hidden=!adminRouteShown({view,subview:card.dataset.subview},view,selected)",
		// search excludes technical routes while expert mode is disabled
		"!adminExpertMode()&&adminExpertRoute(item.view,item.subview)?t('admin_expert_mode','Expertenmodus'):''",
	} {
		if !strings.Contains(js, part) {
			t.Errorf("admin.js missing %q", part)
		}
	}
	nav := read("classic-navigation.js")
	for _, part := range []string{
		"&&adminRouteShown(route,view,subview));",
		"root.append(adminExpertToggle());",
	} {
		if !strings.Contains(nav, part) {
			t.Errorf("classic-navigation.js missing %q", part)
		}
	}
	// Every expert route must exist, or a typo would silently show the page.
	for _, route := range []string{"providers/music-assistant", "providers/sendspin", "tts/cache", "hardware/fan", "system/display", "system/performance", "system/terminal", "maintenance/logs"} {
		view, subview, _ := strings.Cut(route, "/")
		start := strings.Index(js, "\n "+view+":{tabs:[")
		end := strings.Index(js[max(start, 0):], "\n ]}")
		if start < 0 || end < 0 || !strings.Contains(js[start:start+end], "{id:'"+subview+"',") {
			t.Errorf("expert route %s is not an admin tab", route)
		}
	}
	if !strings.Contains(read("index.html"), `data-admin-view="smart-home"`) {
		t.Error("expert route smart-home/ has no view")
	}
	if !strings.Contains(read("admin.css"), ".admin-expert-toggle input:checked") || !strings.Contains(read("appearance.css"), `html[data-admin-appearance="light"] .admin-expert-toggle`) {
		t.Error("expert switch styles missing for dark or light appearance")
	}
	for _, lang := range []string{"de", "en", "es", "fr", "it", "nl", "sv"} {
		var translation map[string]string
		if err := json.Unmarshal([]byte(read(filepath.Join("locales", lang+".json"))), &translation); err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"admin_expert_mode", "admin_expert_mode_hint"} {
			if translation[key] == "" {
				t.Errorf("%s missing %s", lang, key)
			}
		}
	}
}
