package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"time"

	"mupibox/internal/certificate"
)

const certificateTimer = "mupibox-acme.timer"

// certificateUnits controls mupibox-acme@.service. The agent only stores the
// settings; it neither goes online nor reads the certificate.
type certificateUnits struct{}

func (certificateUnits) Available() bool {
	for _, path := range []string{"/opt/mupibox-release/current/bin/mupibox-acme", "/etc/systemd/system/mupibox-acme@.service", "/etc/systemd/system/" + certificateTimer} {
		if _, err := os.Stat(path); err != nil {
			return false
		}
	}
	return true
}

func certificateUnit(mode string) string { return "mupibox-acme@" + mode + ".service" }

func (certificateUnits) Running(ctx context.Context) bool {
	for _, mode := range []string{"test", "issue", "auto"} {
		switch systemctlQuery(ctx, "is-active", certificateUnit(mode)) {
		case "active", "activating", "deactivating":
			return true
		}
	}
	return false
}

func (certificateUnits) Start(ctx context.Context, mode string) error {
	return privilegedSystemctl(ctx, "start", "--no-block", certificateUnit(mode))
}

func (certificateUnits) Timer(ctx context.Context, enabled bool) error {
	if enabled {
		return ensureUnitsEnabled(ctx, []string{certificateTimer}, true)
	}
	return ensureUnitsDisabled(ctx, []string{certificateTimer})
}

var certificateController = &certificate.Controller{ConfigDir: "/var/lib/mupibox-acme", LiveDir: "/var/lib/mupibox-tls", Services: certificateUnits{}}

func handleCertificate(input request) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var s certificate.Status
	var err error
	switch input.Action {
	case "certificate-status":
		s, err = certificateController.Status(ctx)
	case "certificate-update":
		if input.CertificateSettings == nil {
			return "", errors.New("missing certificate settings")
		}
		s, err = certificateController.Update(ctx, *input.CertificateSettings)
	case "certificate-test":
		s, err = certificateController.Test(ctx)
	case "certificate-enable":
		s, err = certificateController.Enable(ctx, input.Enabled)
	case "certificate-remove":
		s, err = certificateController.Remove(ctx)
	default:
		return "", errors.New("invalid certificate action")
	}
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(s)
	return string(b), err
}
