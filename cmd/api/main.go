// Command api runs the applytrack REST API.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/venupagadala/applytrack/internal/applications"
	"github.com/venupagadala/applytrack/internal/httpapi"
	"github.com/venupagadala/applytrack/internal/postgres"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(log); err != nil {
		log.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	apiKey := os.Getenv("API_KEY")
	if apiKey == "" {
		return errors.New("API_KEY must be set")
	}
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var store applications.Store
	if dbURL := os.Getenv("DATABASE_URL"); dbURL != "" {
		connectCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		pg, err := postgres.Open(connectCtx, dbURL)
		if err == nil {
			err = pg.Migrate(connectCtx)
		}
		cancel()
		if err != nil {
			return err
		}
		defer pg.Close()
		store = pg
		log.Info("using postgres store")
	} else {
		store = applications.NewMemoryStore()
		log.Warn("DATABASE_URL not set: using in-memory store, data is lost on restart")
	}

	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           httpapi.New(store, apiKey, log, strings.Split(os.Getenv("CORS_ORIGINS"), ",")...),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Info("listening", "addr", srv.Addr)
		errCh <- srv.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}

	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}
