// Command api runs the applytrack REST API.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/venupagadala/applytrack/internal/applications"
	"github.com/venupagadala/applytrack/internal/followup"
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

	policy, err := followUpPolicy()
	if err != nil {
		return err
	}
	if policy.After > 0 {
		go followup.Run(ctx, store, policy, time.Minute, 6*time.Hour, log)
		log.Info("automatic follow-ups on", "after_days", int(policy.After.Hours()/24))
	}

	srv := &http.Server{
		Addr: ":" + port,
		Handler: httpapi.New(store, log, httpapi.Config{
			APIKey:      apiKey,
			CORSOrigins: strings.Split(os.Getenv("CORS_ORIGINS"), ","),
			FollowUp:    policy,
		}),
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

// followUpPolicy reads FOLLOW_UP_AFTER_DAYS (default 10; 0 turns automatic follow-ups off).
func followUpPolicy() (applications.FollowUpPolicy, error) {
	days := 10
	if v := os.Getenv("FOLLOW_UP_AFTER_DAYS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return applications.FollowUpPolicy{}, errors.New("FOLLOW_UP_AFTER_DAYS must be a whole number of days, 0 or more")
		}
		days = n
	}
	return applications.FollowUpPolicy{
		After:          time.Duration(days) * 24 * time.Hour,
		AfterInterview: 3 * 24 * time.Hour,
		MaxNudges:      2,
		DueIn:          48 * time.Hour,
	}, nil
}
