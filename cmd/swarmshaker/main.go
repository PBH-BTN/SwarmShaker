package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/PBH-BTN/SwarmShaker/internal/config"
	"github.com/PBH-BTN/SwarmShaker/internal/metrics"
	"github.com/PBH-BTN/SwarmShaker/internal/store"
	"github.com/PBH-BTN/SwarmShaker/internal/swarm"
	"github.com/PBH-BTN/SwarmShaker/internal/transport"
	"github.com/PBH-BTN/SwarmShaker/internal/web"
)

func main() {
	path := flag.String("config", "", "YAML file (default: ./config.yml if present)")
	check := flag.Bool("check-config", false, "validate configuration and exit")
	flag.Parse()
	if *path == "" {
		if _, err := os.Stat("config.yml"); !os.IsNotExist(err) {
			*path = "config.yml"
		}
	}
	c, err := config.Load(*path)
	if err != nil {
		fmt.Fprintln(os.Stderr, "configuration:", err)
		os.Exit(2)
	}
	if *check {
		fmt.Println("configuration OK")
		return
	}
	var level slog.Level
	level.UnmarshalText([]byte(c.Server.LogLevel))
	opts := &slog.HandlerOptions{Level: level}
	var logger slog.Handler = slog.NewJSONHandler(os.Stdout, opts)
	if c.Server.LogFormat == "text" {
		logger = slog.NewTextHandler(os.Stdout, opts)
	}
	slog.SetDefault(slog.New(logger))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err = run(ctx, c); err != nil {
		slog.Error("service stopped", "error", err)
		os.Exit(1)
	}
}

func run(parent context.Context, c config.Config) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	db, err := store.Open(ctx, c.Storage)
	if err != nil {
		return err
	}
	defer db.Close()
	var servers []*http.Server
	var listeners []net.Listener
	bind := func(addr string) error {
		l, e := net.Listen("tcp", addr)
		if e != nil {
			return e
		}
		listeners = append(listeners, l)
		servers = append(servers, &http.Server{
			Addr:              addr,
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       10 * time.Second,
			WriteTimeout:      15 * time.Second,
			IdleTimeout:       time.Minute,
			MaxHeaderBytes:    32768,
		})
		return nil
	}
	defer func() {
		for _, l := range listeners {
			l.Close()
		}
	}()
	if c.Web.Enabled {
		if err = bind(c.Web.ListenAddr); err != nil {
			return err
		}
	}
	if c.Metrics.Enabled {
		if err = bind(c.Metrics.ListenAddr); err != nil {
			return err
		}
	}
	sockets, err := transport.Listen(c)
	if err != nil {
		return err
	}
	stats := metrics.New(c.Metrics.IncludePerSwarmLabels)
	m, err := swarm.New(ctx, c, sockets, db, stats)
	if err != nil {
		sockets.Close()
		return err
	}
	if c.Web.Enabled {
		servers[0].Handler = web.Handler(m, c.Web)
	}
	if c.Metrics.Enabled {
		servers[len(servers)-1].Handler = stats.Handler(c.Metrics.Path)
	}
	failed := make(chan error, len(servers))
	for i, srv := range servers {
		slog.Info("HTTP listening", "address", srv.Addr)
		go func() {
			if e := srv.Serve(listeners[i]); e != nil && !errors.Is(e, http.ErrServerClosed) {
				failed <- e
			}
		}()
	}
	done := make(chan error, 1)
	go func() { done <- m.Run(); close(done) }()
	slog.Info("SwarmShaker listening", "address", c.Server.ListenAddr, "port", c.Server.Port, "tcp", c.Server.EnableTCP, "utp", c.Server.EnableUTP, "mode", c.Protocol.Encryption.Mode)
	select {
	case <-ctx.Done():
	case err = <-failed:
	case err = <-done:
	}
	cancel()
	stopCtx, stop := context.WithTimeout(context.Background(), c.Server.ShutdownTimeout)
	defer stop()
	for _, s := range servers {
		if e := s.Shutdown(stopCtx); e != nil {
			s.Close()
			err = errors.Join(err, e)
		}
	}
	select {
	case e := <-done:
		return errors.Join(err, e)
	case <-stopCtx.Done():
		return errors.Join(err, stopCtx.Err())
	}
}
