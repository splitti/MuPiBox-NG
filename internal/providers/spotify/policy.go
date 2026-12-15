package spotify

import (
	"context"
	"errors"
	"io"
	"net/http"
)

var ErrUseDisabled = errors.New("Spotify requires enabling the provider and confirming Spotify's terms in Admin")

// GateNetwork sets the shared policy before the clients are used. Every
// request, including redirects, token refreshes and background catalog
// requests, checks the current settings immediately before transport.
func GateNetwork(allowed func() bool, auth *AuthManager, web *WebAPIClient, embed *EmbedClient, session func() context.Context) {
	for _, client := range []*http.Client{auth.httpClient, web.http, embed.http} {
		client.Transport = policyTransport{allowed: allowed, session: session, next: http.DefaultTransport}
	}
}

type policyTransport struct {
	allowed func() bool
	session func() context.Context
	next    http.RoundTripper
}

func (t policyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if !t.allowed() {
		return nil, ErrUseDisabled
	}
	if t.session == nil {
		return t.next.RoundTrip(req)
	}
	session := t.session()
	if session.Err() != nil {
		return nil, ErrUseDisabled
	}
	ctx, cancel := context.WithCancel(req.Context())
	stop := context.AfterFunc(session, cancel)
	release := func() { stop(); cancel() }
	resp, err := t.next.RoundTrip(req.Clone(ctx))
	if err != nil {
		release()
		return nil, err
	}
	resp.Body = &policyBody{ReadCloser: resp.Body, release: release}
	return resp, nil
}

// The request remains cancellable until its response body is closed.
type policyBody struct {
	io.ReadCloser
	release func()
}

func (b *policyBody) Close() error {
	defer b.release()
	return b.ReadCloser.Close()
}
