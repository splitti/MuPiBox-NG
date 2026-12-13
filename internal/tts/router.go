package tts

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"mupibox/internal/store"
)

// RoutingEngine lets one Manager/cache pipeline serve local and online
// synthesis backends. The selected store.TTSVoice.Engine decides which
// concrete engine renders a job.
type RoutingEngine struct {
	engines map[string]Engine
}

func NewRoutingEngine(engines ...Engine) *RoutingEngine {
	r := &RoutingEngine{engines: map[string]Engine{}}
	for _, engine := range engines {
		if engine == nil {
			continue
		}
		name := strings.TrimSpace(engine.Name())
		if name != "" {
			r.engines[name] = engine
		}
	}
	return r
}

func (r *RoutingEngine) Name() string { return "router" }

func (r *RoutingEngine) Version() string {
	if r == nil {
		return ""
	}
	names := make([]string, 0, len(r.engines))
	for name := range r.engines {
		names = append(names, name)
	}
	sort.Strings(names)
	parts := make([]string, 0, len(names))
	for _, name := range names {
		parts = append(parts, name+"="+r.engines[name].Version())
	}
	return strings.Join(parts, ",")
}

func (r *RoutingEngine) HasEngine(name string) bool {
	if r == nil {
		return false
	}
	_, ok := r.engines[strings.TrimSpace(name)]
	return ok
}

func (r *RoutingEngine) EngineVersion(name string) (string, bool) {
	if r == nil {
		return "", false
	}
	engine, ok := r.engines[strings.TrimSpace(name)]
	if !ok {
		return "", false
	}
	return engine.Version(), true
}

func (r *RoutingEngine) Synthesize(ctx context.Context, voice store.TTSVoice, text string, outPath string, backgroundCPUPercent int) error {
	if r == nil {
		return fmt.Errorf("TTS routing engine is unavailable")
	}
	name := strings.TrimSpace(voice.Engine)
	engine, ok := r.engines[name]
	if !ok {
		return fmt.Errorf("TTS engine %q is not available", name)
	}
	return engine.Synthesize(ctx, voice, text, outPath, backgroundCPUPercent)
}

func (r *RoutingEngine) Close() error {
	if r == nil {
		return nil
	}
	var first error
	for _, engine := range r.engines {
		if closer, ok := engine.(engineCloser); ok {
			if err := closer.Close(); err != nil && first == nil {
				first = err
			}
		}
	}
	return first
}
