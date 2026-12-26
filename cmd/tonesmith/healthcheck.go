package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/spf13/cobra"

	"github.com/Toshik1978/tonesmith/internal/config"
)

const (
	// healthcheckPath is the probe of the process alone: it answers 200 while the process is up and asks nothing of
	// the database, so an outage of it does not get a healthy process restarted.
	healthcheckPath = "/healthz/live"

	// defaultHealthcheckTimeout bounds the whole probe. It is shorter than the timeout of the container HEALTHCHECK.
	defaultHealthcheckTimeout = 3 * time.Second
)

// newHealthcheckCommand returns the healthcheck subcommand, which asks the running service on its listen address
// whether it is alive and exits. The image has no shell and no curl, so the container HEALTHCHECK runs this command.
//
// It loads the configuration like the service, which it runs next to: the container HEALTHCHECK has the environment and
// the secret files of the container. cfg is that configuration, which the root loads before the command runs.
//
// Exit codes: 0 when the service answers 200, 1 when it does not answer in time or answers anything else, 2 for an
// invalid command line or configuration. Nothing is printed on success, and the reason goes to stderr.
func newHealthcheckCommand(cfg *config.Config) *cobra.Command {
	var timeout time.Duration

	cmd := &cobra.Command{
		Use:         "healthcheck",
		Short:       "Probe the running service on its listen address and exit 0 when it is alive",
		Args:        cobra.NoArgs,
		Annotations: map[string]string{needsSettings: ""},
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := probe(cmd.Context(), probeURL(cfg.ListenAddr), timeout); err != nil {
				return runtimeFailure(err)
			}

			return nil
		},
	}

	cmd.Flags().DurationVar(&timeout, "timeout", defaultHealthcheckTimeout, "how long the probe may take")

	return cmd
}

// probeURL returns the URL of the liveness probe of a service that listens on addr. A listener on every interface
// (no host, or an unspecified address of either family) is probed on 127.0.0.1: it serves IPv4 there whether or not
// the host has IPv6, while ::1 does not answer in a container without IPv6.
func probeURL(addr string) string {
	host, port, _ := net.SplitHostPort(addr)

	if ip := net.ParseIP(host); host == "" || ip != nil && ip.IsUnspecified() {
		host = "127.0.0.1"
	}

	return "http://" + net.JoinHostPort(host, port) + healthcheckPath
}

// probe asks url and returns nil only for the answer 200, within timeout.
func probe(ctx context.Context, url string, timeout time.Duration) error {
	if timeout <= 0 {
		return errors.New("the timeout must be positive")
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return fmt.Errorf("building the request: %w", err)
	}

	// A redirect is not the answer 200, so none is followed.
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("the service does not answer: %w", err)
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("the service answered %s, want 200 OK", resp.Status)
	}

	return nil
}
