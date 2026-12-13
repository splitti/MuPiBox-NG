//go:build !linux

package server

// MuPiBox itself runs on Linux; other development hosts can still compile
// the Games API and use its touch/keyboard input paths.
type gamepadSnapshot struct {
	LeftShoulder bool   `json:"leftShoulder"`
	Select       bool   `json:"select"`
	West         bool   `json:"west"`
	Connected    bool   `json:"connected"`
	Bluetooth    bool   `json:"bluetooth"`
	Name         string `json:"name,omitempty"`
	Left         bool   `json:"left"`
	Right        bool   `json:"right"`
	Down         bool   `json:"down"`
	Up           bool   `json:"up"`
	Sprint       bool   `json:"sprint"`
	Mute         bool   `json:"mute"`
	Jump         bool   `json:"jump"`
	Music        bool   `json:"music"`
	Start        bool   `json:"start"`
}

type noGamepad struct{}

func (noGamepad) snapshot() gamepadSnapshot { return gamepadSnapshot{} }

var localGamepad noGamepad
