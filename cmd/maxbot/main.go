package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"socratlab/internal/config"
	"socratlab/internal/maxbot"
	"socratlab/internal/storage"
)

func main() {
	if err := run(); err != nil {
		slog.Error("maxbot stopped with error", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	if valErr := cfg.ValidateMaxBot(); valErr != nil {
		return fmt.Errorf("validate config: %w", valErr)
	}

	store, err := storage.OpenMaxBot(cfg.MaxBotDBPath)
	if err != nil {
		return fmt.Errorf("open maxbot store: %w", err)
	}
	defer func() { _ = store.Close() }()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	svc := maxbot.NewService(store, cfg.TeacherMaxIDs, cfg.ServerInternalURL, cfg.InternalAPIToken)

	internalErrCh := make(chan error, 1)
	go func() {
		internalErrCh <- maxbot.RunInternalServer(ctx, cfg.MaxBotInternalAddr, store, cfg.InternalAPIToken)
	}()

	botErrCh := make(chan error, 1)
	go func() {
		if cfg.MaxBotMode == "api" {
			botErrCh <- maxbot.RunMax(ctx, cfg.MaxBotToken, svc)
		} else {
			botErrCh <- maxbot.RunDev(ctx, svc, os.Stdin, os.Stdout)
		}
	}()

	select {
	case <-ctx.Done():
		return nil
	case botErr := <-botErrCh:
		return botErr
	case internalErr := <-internalErrCh:
		return internalErr
	}
}
