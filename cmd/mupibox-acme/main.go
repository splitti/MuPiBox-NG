// mupibox-acme obtains a Let's Encrypt certificate for the box over DNS-01.
//
// It is a thin wrapper around a pinned version of lego and has its own Go
// module, so lego's dependencies never reach the player. It runs only while
// the feature is switched on, from mupibox-acme@.service:
//
//	mupibox-acme run test|issue|auto   as an unprivileged dynamic user
//	mupibox-acme publish               afterwards, as root
//
// "run" talks to the network and knows the DNS credentials. "publish" does
// neither: it checks what "run" left behind and hands it to the web server.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	legolog "github.com/go-acme/lego/v5/log"
)

var version = "dev"

const (
	resultFile = "result.json"
	pairFile   = "certificate.pem"
)

type attempt struct {
	OK       bool   `json:"ok"`
	At       int64  `json:"at"`
	Revision string `json:"revision,omitempty"`
	Code     string `json:"code,omitempty"`
	Detail   string `json:"detail,omitempty"`
}

// result survives between runs in the state directory of the service.
type result struct {
	Test     *attempt `json:"test,omitempty"`
	Issue    *attempt `json:"issue,omitempty"`
	Failures int      `json:"failures,omitempty"`
}

// Protects the limits of Let's Encrypt (5 failed validations per name and
// hour), whatever the user clicks and however often the box is restarted.
const manualPause = 10 * time.Minute

// backoff doubles from 6 hours to a week, at most a day shortly before expiry.
func backoff(failures int, left time.Duration) time.Duration {
	if failures <= 0 {
		return 0
	}
	pause := 6 * time.Hour << min(failures-1, 5)
	limit := 7 * 24 * time.Hour
	if left > 0 && left < limit {
		limit = 24 * time.Hour
	}
	return min(pause, limit)
}

// due decides without any network access whether a new certificate is needed.
func due(mode string, c config, r result, current pair, now time.Time) (bool, string) {
	var left time.Duration
	if leaf, err := current.check(c.FQDN, now, nil, false); err == nil {
		left = leaf.NotAfter.Sub(now)
		if left > leaf.NotAfter.Sub(leaf.NotBefore)/3 {
			return false, "the certificate is still valid long enough"
		}
	}
	if r.Issue == nil || r.Issue.OK {
		return true, ""
	}
	pause := manualPause
	if (mode == "auto" || r.Issue.Code == codeRateLimit) && r.Issue.Code != codeInterrupted {
		pause = backoff(r.Failures, left)
	}
	since := now.Sub(time.Unix(r.Issue.At, 0))
	// A clock that jumped back must not block forever.
	if since >= 0 && since < pause {
		return false, "waiting after a failed attempt"
	}
	return true, ""
}

// lockWait is long enough for a run that finds nothing to do.
var lockWait = 2 * time.Minute

// lock lets one run at a time touch the DNS record and the files here: the
// timer and the administrator can start the unit at the same moment. The
// kernel releases it when the program ends, however that happens.
func lock(ctx context.Context, dir string) (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, lockWait)
	defer cancel()
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return f, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			f.Close()
			return nil, err
		}
		select {
		case <-ctx.Done():
			f.Close()
			return nil, nil
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func run(ctx context.Context, mode, credential, dir string, now time.Time) error {
	started := time.Now()
	held, err := lock(ctx, dir)
	if err != nil {
		return err
	}
	if held == nil {
		fmt.Println("mupibox-acme: another run is still active, nothing done")
		return nil
	}
	defer held.Close()
	// Everything below reads what the other run left behind.
	now = now.Add(time.Since(started))
	var c config
	if err := readJSON(credential, &c); err != nil {
		return fmt.Errorf("settings: %w", err)
	}
	if c.FQDN == "" {
		// Removed: forget the accounts and the certificate as well.
		for _, name := range []string{"account-staging.json", "account-production.json", resultFile, pairFile} {
			if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		return nil
	}
	var r result
	_ = readJSON(filepath.Join(dir, resultFile), &r)
	if !c.TermsAccepted {
		return errors.New("the terms of the CA have not been accepted")
	}
	environment, record := "production", &r.Issue
	if mode == "test" {
		environment, record = "staging", &r.Test
	} else {
		if !c.Enabled {
			return nil
		}
		raw, _ := readRegular(filepath.Join(dir, pairFile))
		if ok, why := due(mode, c, r, split(raw), now); !ok {
			fmt.Println("mupibox-acme: nothing to do,", why)
			return nil
		}
	}
	got, err := obtain(ctx, c, dir, environment)
	if err == nil {
		if _, checkErr := got.check(c.FQDN, time.Now(), nil, false); checkErr != nil {
			err = fail(codeCertificate, "%w", checkErr)
		} else if environment == "production" {
			if writeErr := writeFile(filepath.Join(dir, pairFile), got.join(), 0o600, -1); writeErr != nil {
				err = fail(codeInternal, "%w", writeErr)
			}
		}
	}
	*record = &attempt{OK: err == nil, At: now.Unix(), Revision: c.Revision}
	if err != nil {
		(*record).Code, (*record).Detail = codeInternal, c.redact(err.Error())
		var f *failure
		if errors.As(err, &f) {
			(*record).Code = f.code
		}
	}
	if environment == "production" {
		if err == nil {
			r.Failures = 0
		} else if (*record).Code != codeInterrupted {
			r.Failures++
		}
	}
	if err != nil {
		// The journal can end up in a bug report: no names, no details.
		fmt.Printf("mupibox-acme: %s failed (%s)\n", mode, (*record).Code)
	} else {
		fmt.Printf("mupibox-acme: %s succeeded\n", mode)
	}
	// A refusal is a result, not a broken service: the unit still succeeds.
	return writeJSON(filepath.Join(dir, resultFile), r, 0o600, -1)
}

func main() {
	legolog.SetDefault(slog.New(slog.DiscardHandler))
	var err error
	switch {
	case len(os.Args) == 2 && os.Args[1] == "version":
		fmt.Println(version)
	case len(os.Args) == 3 && os.Args[1] == "run" && (os.Args[2] == "test" || os.Args[2] == "issue" || os.Args[2] == "auto"):
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
		defer stop()
		err = run(ctx, os.Args[2], filepath.Join(os.Getenv("CREDENTIALS_DIRECTORY"), "config"), os.Getenv("STATE_DIRECTORY"), time.Now())
	case len(os.Args) == 2 && os.Args[1] == "publish":
		err = publish("/var/lib/mupibox-acme/config.json", os.Getenv("STATE_DIRECTORY"), "/var/lib/mupibox-tls", time.Now())
	default:
		err = errors.New("usage: mupibox-acme run test|issue|auto | publish | version")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "mupibox-acme:", err)
		os.Exit(1)
	}
}
