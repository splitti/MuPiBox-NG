package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// All phone settings routes must reuse the desktop taxonomy; otherwise nested
// settings such as Cover Flow vanish from the phone drawer and search.
func TestMobileAdminMenuUsesAllDesktopSettingsRoutesAndSearchesControls(t *testing.T) {
	handler := Handler()
	get := func(path string) string {
		t.Helper()
		result := httptest.NewRecorder()
		handler.ServeHTTP(result, httptest.NewRequest(http.MethodGet, path, nil))
		if result.Code != 200 {
			t.Fatalf("%s: HTTP %d", path, result.Code)
		}
		return result.Body.String()
	}
	js := get("/admin/admin.js")
	required := []string{
		"const allRoutes=classicGroupRoutes(id)",
		"const MOBILE_MENU_GROUPS=['content','settings']",
		"adminRouteSearchText(route.view,route.subview)",
		"function adminRouteSearchText(view,subview='')",
		"adminRouteSearchText(item.view,item.subview)",
		"fieldset.dataset.adminSubview!==subview",
		"content_display_coverflow",
		"mobile-menu-route-hint",
	}
	for _, marker := range required {
		if !strings.Contains(js, marker) {
			t.Errorf("mobile settings route/search missing %q", marker)
		}
	}
	mobileMenu := js[strings.Index(js, "function renderMobileMore(){"):strings.Index(js, "function applyAdminMobileLabels()")]
	if strings.Contains(mobileMenu, "ADMIN_SETTINGS_CATEGORIES.map(cat=>({view:'settings',subview:cat.id") {
		t.Fatal("phone menu still collapses all settings routes into only category landing pages")
	}
	css := get("/admin/admin.css")
	if !strings.Contains(css, ".mobile-more-list .mobile-menu-route-hint") {
		t.Fatal("player page's Cover Flow hint is not rendered in the mobile navigation")
	}
	html := get("/admin/")
	for _, mark := range []string{"id=\"content-display-settings\"", "data-content-display-choice=\"coverflow\"", "name=\"content_display_mode\""} {
		if !strings.Contains(html, mark) {
			t.Errorf("player setting not present in HTML: %q", mark)
		}
	}
}
