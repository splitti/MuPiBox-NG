package remoteconfig

import (
	"os"
	"strings"
)

const DefaultRelayURL = "wss://app.mupibox.de/relay/v1"

func RelayURL() string {
	if value := strings.TrimSpace(os.Getenv("MUPIBOX_REMOTE_RELAY_URL")); value != "" {
		return value
	}
	return DefaultRelayURL
}
