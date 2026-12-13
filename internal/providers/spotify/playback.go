package spotify

import "context"

// PlaybackClient is the provider-neutral control surface used by MuPiBox.
// go-librespot and Spotify Soloist both implement this contract.
type PlaybackClient interface {
	FetchStatus(context.Context) (Status, error)
	Play(context.Context, string, string) error
	Pause(context.Context) error
	Resume(context.Context) error
	Next(context.Context) error
	Previous(context.Context) error
	Seek(context.Context, int64) error
	SetVolume(context.Context, int) error
}

// PlaybackManager owns cached playback state and an event stream.
type PlaybackManager interface {
	Client() PlaybackClient
	Status() Status
	OnEvent(func(string, Status))
	Run(context.Context)
}
