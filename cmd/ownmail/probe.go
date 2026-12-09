package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/ownlabs-dev/ownmail/internal/api"
	"github.com/ownlabs-dev/ownmail/internal/probe"
	"github.com/ownlabs-dev/ownmail/internal/timeouts"
)

type probeFlags struct {
	listen, name, trustedProxies string
	perHost, perRequester        int
	maxRunning                   int
}

func probeFlagSet(f *probeFlags) *flag.FlagSet {
	fs := flag.NewFlagSet("probe", flag.ContinueOnError)
	fs.StringVar(&f.listen, "listen", ":8081", "address of the checking service (plain HTTP, meant to sit behind a reverse proxy with HTTPS)")
	fs.StringVar(&f.name, "name", "", "the name this machine greets mail servers with; \"\" for ownmail-probe.invalid")
	fs.StringVar(&f.trustedProxies, "trusted-proxies", "", "addresses or CIDRs of reverse proxies whose X-Forwarded-For names the requesting address, separated by commas")
	fs.IntVar(&f.perHost, "per-host", 6, "checks of one mail server name per hour")
	fs.IntVar(&f.perRequester, "per-requester", 20, "checks per hour from one address (an IPv6 /64 counts as one)")
	fs.IntVar(&f.maxRunning, "max-running", 4, "checks that run at the same time")
	return fs
}

// probeEnv reads the flags of probe from OWNMAIL_PROBE_<NAME>, so they
// never mix with those of serve (OWNMAIL_LISTEN) on the same machine.
func probeEnv(name string) (string, bool) {
	return os.LookupEnv(strings.Replace(name, "OWNMAIL_", "OWNMAIL_PROBE_", 1))
}

func runProbe(args []string) error {
	var f probeFlags
	fs := probeFlagSet(&f)
	if err := parseFlags(fs, args, probeEnv); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("probe takes no arguments, got %q", fs.Args())
	}
	trusted, err := api.ParseTrustedProxies(f.trustedProxies)
	if err != nil {
		return fmt.Errorf("-trusted-proxies: %w", err)
	}
	if f.name != "" {
		n, ok := probe.NormalizeHost(f.name)
		if !ok {
			return fmt.Errorf("-name: %q is not a host name", f.name)
		}
		f.name = n
	}
	srv := probe.New(probe.Options{Name: f.name, PerHost: f.perHost, PerRequester: f.perRequester,
		MaxRunning: f.maxRunning, TrustedProxies: trusted, Logger: slog.Default()})
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ln, err := net.Listen("tcp", f.listen)
	if err != nil {
		return fmt.Errorf("-listen: %w", err)
	}
	httpSrv := timeouts.Server(f.listen, srv.Handler())
	done := make(chan error, 1)
	go func() { done <- httpSrv.Serve(ln) }()
	slog.Info("ownmail probe started", "version", version, "listen", ln.Addr().String())
	select {
	case <-ctx.Done():
	case err := <-done:
		return err
	}
	sctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return httpSrv.Shutdown(sctx)
}
