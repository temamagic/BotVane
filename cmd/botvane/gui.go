//go:build !headless

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"botvane/internal/runner"
	"botvane/internal/web"
)

const guiUsage = "\n  botvane gui [-strict-api] [-url URL] [-dir scenarios] [-reports-dir reports] [-listen 127.0.0.1:8080] [-reset-url URL] [-fixture-url URL]"

func guiCommand(ctx context.Context, args []string, out io.Writer) int {
	flags := flag.NewFlagSet("gui", flag.ContinueOnError)
	flags.SetOutput(out)
	base := flags.String("url", defaultURL(), "tgfake base URL")
	dir := flags.String("dir", "scenarios", "directory of scenario files")
	addr := flags.String("listen", "127.0.0.1:8080", "local listen address")
	reports := flags.String("reports-dir", defaultReportsDir(), "directory for JSON artifacts (empty disables saving)")
	strict := flags.Bool("strict-api", false, "fail on unsuccessful Bot API responses")
	fixture := flags.String("fixture-url", "", "loopback fixture and coverage adapter URL")
	resetURL := flags.String("reset-url", "", "optional local HTTP endpoint to reset test chat data")
	if err := flags.Parse(args); err != nil {
		return flagExit(err)
	}
	if flags.NArg() != 0 {
		flags.Usage()
		return 2
	}
	if *strict {
		ctx = runner.WithStrictAPI(ctx)
	}
	if *fixture != "" {
		var err error
		ctx, err = runner.WithFixture(ctx, *fixture)
		if err != nil {
			fmt.Fprintln(out, err)
			return 2
		}
		if *resetURL == "" {
			*resetURL = strings.TrimSuffix(*fixture, "/") + "/fixture/reset"
		}
	}
	if err := serve(ctx, *dir, *base, *addr, *reports, *resetURL, out); err != nil {
		fmt.Fprintln(out, err)
		return 2
	}
	return 0
}

func serve(ctx context.Context, dir, base, addr, reportsDir, resetURL string, output io.Writer) error {
	handler, err := web.HandlerWithFixtureReset(dir, base, reportsDir, resetURL)
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	server := &http.Server{
		Handler: handler, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second,
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	fmt.Fprintf(output, "BotVane GUI  http://%s\n", listener.Addr())
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = server.Close()
		case <-done:
		}
	}()
	err = server.Serve(listener)
	close(done)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
