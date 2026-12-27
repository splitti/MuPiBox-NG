package server

import (
	"time"

	"mupibox/internal/rfid"
	"mupibox/internal/store"
)

// openPN5180 checks the two GPIO lines against everything else wired to the
// header before touching them.
func (a *API) openPN5180(readerID, devicePath, name string, debounceMS int) (rfid.Reader, error) {
	settings, ok, err := a.currentBoxSettingsOrDefault()
	if err != nil {
		return nil, err
	}
	if ok {
		check := settings
		check.RFID.Enabled = true
		check.RFID.SelectedReaderType = string(rfid.ReaderTypePN5180SPI)
		check.RFID.SelectedReaderDevicePath = devicePath
		if err := store.ValidateBoxSettings(check); err != nil {
			return nil, err
		}
	}
	return rfid.NewPN5180Reader(readerID, devicePath, name, gpioChipPath,
		settings.RFID.BusyPin, settings.RFID.ResetPin, time.Duration(debounceMS)*time.Millisecond)
}
