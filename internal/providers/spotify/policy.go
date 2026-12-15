package spotify

import (
	"errors"
	"net/http"
)

var ErrUseDisabled = errors.New("Spotify requires enabling the provider and confirming Spotify's terms in Admin")

// GateNetwork sets the shared policy before the clients are used. Every
// request, including redirects, token refreshes and background catalog
// requests, checks the current settings immediately before transport.
func GateNetwork(allowed func() bool, auth *AuthManager, web *WebAPIClient, embed *EmbedClient) {
	for _, client := range []*http.Client{auth.httpClient, web.http, embed.http} {
		client.Transport = policyTransport{allowed: allowed, next: http.DefaultTransport}
	}
}

type policyTransport struct {
	allowed func() bool
	next    http.RoundTripper
}

func (t policyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if !t.allowed() {
		return nil, ErrUseDisabled
	}
	return t.next.RoundTrip(req)
}
