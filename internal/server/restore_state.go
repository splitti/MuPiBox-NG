package server

// swapDatabase replaces the content of the database. Some states live in
// memory and are written back later: play time and profiles, alarms, app
// timers, the listening report and the Spotify account. Without this they
// would overwrite what the backup has just brought back.
func (a *API) swapDatabase(swap func() error) error {
	if a.SpotifyAuth == nil {
		return a.swapDatabaseLocked(swap)
	}
	// Outermost: it may wait for a refresh that is under way.
	return a.SpotifyAuth.ReplaceStored(func() error { return a.swapDatabaseLocked(swap) })
}

func (a *API) swapDatabaseLocked(swap func() error) error {
	a.parentalRuntimeMu.Lock()
	defer a.parentalRuntimeMu.Unlock()
	a.alarms.mu.Lock()
	defer a.alarms.mu.Unlock()
	a.pluginTimers.mu.Lock()
	defer a.pluginTimers.mu.Unlock()
	a.smartListening.mu.Lock()
	defer a.smartListening.mu.Unlock()
	err := swap()
	a.childLibs.forget()
	a.parentalRuntimeLoaded, a.parentalRuntimeSaved = false, nil
	a.alarms.loaded = false
	a.smartListening.loaded, a.smartListening.dirty = false, false
	if timerErr := a.pluginTimers.loadLocked(a.Store); err == nil {
		err = timerErr
	}
	return err
}
