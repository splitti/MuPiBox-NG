package server

import (
	"mupibox/internal/pluginapps"
	"sort"
	"sync"
	"time"
)

// App activity is a memory-only, bounded set of method names and request
// counts. Payloads, credentials, URLs and user media are NEVER recorded.
// A request being listed does not mean it succeeded (denied attempts count).
const maxActivityApps = 128
const maxActivityMethods = 32

type appSecurityActivity struct {
	LastRequest time.Time         `json:"last_request"`
	Requests    uint64            `json:"requests"`
	Methods     map[string]uint64 `json:"methods"`
}

type appActivityRegistry struct {
	mu      sync.Mutex
	entries map[string]appSecurityActivity
}

var communityAppActivity = appActivityRegistry{entries: make(map[string]appSecurityActivity)}

func (r *appActivityRegistry) record(id, method string) {
	if !pluginapps.CheckID(id) || len(method) < 1 || len(method) > 80 {
		return
	}
	// Only registered SDK names, never arbitrary text supplied by an app.
	valid := method == "host.context" || method == "host.capabilities" || method == "app.exit" || method == "guest.controller.snapshot"
	if !valid {
		for _, cap := range pluginSDKCapabilities {
			if cap.Method == method {
				valid = true
				break
			}
		}
	}
	if !valid {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	item, exists := r.entries[id]
	if !exists && len(r.entries) >= maxActivityApps {
		oldest := ""
		var at time.Time
		for key, v := range r.entries {
			if oldest == "" || v.LastRequest.Before(at) {
				oldest, at = key, v.LastRequest
			}
		}
		delete(r.entries, oldest)
	}
	if item.Methods == nil {
		item.Methods = make(map[string]uint64)
	}
	item.LastRequest = time.Now().UTC()
	if item.Requests < ^uint64(0) {
		item.Requests++
	}
	if _, exists := item.Methods[method]; exists || len(item.Methods) < maxActivityMethods {
		if item.Methods[method] < ^uint64(0) {
			item.Methods[method]++
		}
	}
	r.entries[id] = item
}

func (r *appActivityRegistry) snapshot(id string) appSecurityActivity {
	r.mu.Lock()
	defer r.mu.Unlock()
	source := r.entries[id]
	result := appSecurityActivity{LastRequest: source.LastRequest, Requests: source.Requests, Methods: make(map[string]uint64)}
	keys := make([]string, 0, len(source.Methods))
	for k := range source.Methods {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		result.Methods[k] = source.Methods[k]
	}
	return result
}
