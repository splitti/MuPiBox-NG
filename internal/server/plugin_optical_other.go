//go:build !linux

package server

import "errors"

func opticalDiscDetails(string) (opticalDiscInfo, error) {
	return opticalDiscInfo{}, errors.New("USB CD requires Linux")
}
func opticalDeviceStatus(string) string         { return "unavailable" }
func opticalDeviceControl(string, string) error { return errors.New("USB CD requires Linux") }
