package themepacks

import (
	"fmt"
	"math"
)

// ElementStyle applies only to one of the named, host-rendered surfaces.
// alpha changes the surface fill, never the button click target; cover/title
// elements (which lack a fill) may apply it to the image/text instead.
type ElementStyle struct {
	Opacity       *float64 `json:"opacity,omitempty"`
	TopLeft       *float64 `json:"topLeft,omitempty"`
	TopRight      *float64 `json:"topRight,omitempty"`
	BottomRight   *float64 `json:"bottomRight,omitempty"`
	BottomLeft    *float64 `json:"bottomLeft,omitempty"`
	BorderWidth   *float64 `json:"borderWidth,omitempty"`
	BorderColor   string   `json:"borderColor,omitempty"`
	BorderOpacity *float64 `json:"borderOpacity,omitempty"`
}

var allowedStyleTargets = map[string]bool{
	"background": true, "status.bar": true, "navigation.bar": true, "navigation.back": true,
	"home.heading": true, "home.card": true, "media.list": true, "media.coverflow": true,
	"player.surface": true, "player.cover": true, "player.transport": true,
	"dialog": true,
	"icons":  true,
}

var allowedCornerTargets = map[string]bool{
	"status.bar": true, "navigation.back": true, "home.card": true, "media.list": true,
	"media.coverflow": true, "player.surface": true, "player.cover": true,
	"player.transport": true, "dialog": true,
}

func ValidateVisualStyles(styles map[string]ElementStyle) error {
	if len(styles) > len(allowedStyleTargets) {
		return fmt.Errorf("too many element styles")
	}
	check := func(ptr *float64, min, max float64) bool {
		return ptr == nil || (!math.IsNaN(*ptr) && !math.IsInf(*ptr, 0) && *ptr >= min && *ptr <= max)
	}
	for target, v := range styles {
		if !allowedCornerTargets[target] && (v.TopLeft != nil || v.TopRight != nil || v.BottomRight != nil || v.BottomLeft != nil || v.BorderWidth != nil || v.BorderColor != "" || v.BorderOpacity != nil) {
			return fmt.Errorf("unsupported corners or border on visual target %q", target)
		}
		if !allowedStyleTargets[target] {
			return fmt.Errorf("unsupported visual style target %q", target)
		}
		if !check(v.Opacity, 0, 1) || !check(v.TopLeft, 0, 80) || !check(v.TopRight, 0, 80) ||
			!check(v.BottomRight, 0, 80) || !check(v.BottomLeft, 0, 80) ||
			!check(v.BorderWidth, 0, 8) || !check(v.BorderOpacity, 0, 1) {
			return fmt.Errorf("invalid transparency, border or corner radius for %q", target)
		}
		if v.BorderColor != "" && !colorPattern.MatchString(v.BorderColor) {
			return fmt.Errorf("invalid border color for %q", target)
		}
	}
	return nil
}
