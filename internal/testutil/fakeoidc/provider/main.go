// Command provider runs the OpenID Connect provider of package fakeoidc as a program, for the end-to-end tests
// (scripts/e2e.sh), where the service under test is a process of its own. It is for tests only: it signs in whoever its
// control address says, without asking for anything. No image and no release holds it.
//
// It writes the certificate to trust to -certificate and then, to -details, what a test needs to use it, as JSON: the
// issuer, the address of the control handler ([fakeoidc.Provider.Control]) and the one client it knows.
// It runs until it is interrupted or terminated.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Toshik1978/tonesmith/internal/clock"
	"github.com/Toshik1978/tonesmith/internal/testutil/fakeoidc"
)

// The files are read by the run that started the program only.
const fileMode = 0o600

func main() {
	certificate := flag.String("certificate", "", "file to write the certificate to trust to, in PEM")
	details := flag.String("details", "", "file to write how to use the provider to, in JSON, once it listens")
	flag.Parse()

	if err := run(*certificate, *details); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "fake provider:", err)
		os.Exit(1)
	}
}

func run(certificatePath, detailsPath string) error {
	if certificatePath == "" || detailsPath == "" {
		return errors.New("-certificate and -details are required")
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	provider, err := fakeoidc.Serve(clock.RealClock{})
	if err != nil {
		return fmt.Errorf("starting the provider: %w", err)
	}
	defer provider.Close()

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("listening for control requests: %w", err)
	}

	control := &http.Server{Handler: provider.Control(), ReadHeaderTimeout: time.Second}
	defer control.Close()

	failed := make(chan error, 1)

	go func() { failed <- control.Serve(listener) }()

	if err := os.WriteFile(certificatePath, provider.Certificate, fileMode); err != nil {
		return fmt.Errorf("writing the certificate: %w", err)
	}

	details := map[string]string{
		"issuer":        provider.Issuer(),
		"control":       "http://" + listener.Addr().String(),
		"client_id":     fakeoidc.ClientID,
		"client_secret": fakeoidc.ClientSecret,
	}
	if err := writeDetails(detailsPath, details); err != nil {
		return err
	}

	select {
	case <-ctx.Done():
		return nil
	case err := <-failed:
		return fmt.Errorf("serving control requests: %w", err)
	}
}

// writeDetails writes details to path in one step, so that whoever waits for the file never reads half of it.
func writeDetails(path string, details map[string]string) error {
	encoded, err := json.Marshal(details)
	if err != nil {
		return fmt.Errorf("encoding the details: %w", err)
	}

	unfinished := path + ".tmp"
	if err := os.WriteFile(unfinished, encoded, fileMode); err != nil {
		return fmt.Errorf("writing the details: %w", err)
	}

	if err := os.Rename(unfinished, path); err != nil {
		return fmt.Errorf("writing the details: %w", err)
	}

	return nil
}
