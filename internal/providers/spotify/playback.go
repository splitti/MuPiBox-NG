package spotify

import (
	"context"
	"log"
)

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

// PlayModeClient is implemented by both players; it is separate so that a
// client without it stays a valid PlaybackClient.
type PlayModeClient interface {
	SetShuffle(context.Context, bool) error
	// SetRepeat takes "off", "all" (the album or playlist) or "one".
	SetRepeat(context.Context, string) error
}

// RepeatMode is the repeat state as SetRepeat names it.
func (s Status) RepeatMode() string {
	switch {
	case s.RepeatTrack:
		return "one"
	case s.RepeatContext:
		return "all"
	}
	return "off"
}

// StartInOrder switches shuffle and repeat off before something else starts:
// they belong to what they were chosen for. Spotify itself keeps them, which
// would shuffle an audiobook after yesterday's music.
func StartInOrder(ctx context.Context, now Status, client PlayModeClient) {
	if now.ShuffleContext {
		if err := client.SetShuffle(ctx, false); err != nil {
			log.Printf("spotify: shuffle stays on: %v", err)
		}
	}
	if now.RepeatMode() != "off" {
		if err := client.SetRepeat(ctx, "off"); err != nil {
			log.Printf("spotify: repeat stays on: %v", err)
		}
	}
}

// PlaybackManager owns cached playback state and an event stream.
type PlaybackManager interface {
	Client() PlaybackClient
	Status() Status
	OnEvent(func(string, Status))
	Run(context.Context)
}
