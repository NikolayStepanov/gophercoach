package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"gophercoach/internal/agent"
	"gophercoach/internal/config"
	"gophercoach/internal/llm"
	"gophercoach/internal/report"
	"gophercoach/internal/runner"
	"gophercoach/internal/server"
	"gophercoach/internal/storage"
	"gophercoach/internal/tasks"
)

func main() {
	if err := run(); err != nil {
		slog.Error("server stopped with error", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	if valErr := cfg.ValidateServer(); valErr != nil {
		return fmt.Errorf("validate config: %w", valErr)
	}

	store, err := storage.OpenApp(cfg.DBPath)
	if err != nil {
		return fmt.Errorf("open app db: %w", err)
	}
	defer func() { _ = store.Close() }()

	registry, err := tasks.New(tasks.Options{Dir: cfg.TasksDir})
	if err != nil {
		return fmt.Errorf("load tasks: %w", err)
	}
	if incomplete := registry.Incomplete(); len(incomplete) > 0 {
		slog.Warn("tasks without configured tests", "tasks", incomplete)
	}

	r, err := runner.New(cfg.RunnerMode, runner.Options{
		Timeout:             cfg.CheckTimeout,
		MaxConcurrent:       cfg.MaxConcurrent,
		StudentLintPath:     cfg.StudentLintPath,
		StudentLintBlocking: cfg.StudentLintBlocking,
	})
	if err != nil {
		return fmt.Errorf("init runner: %w", err)
	}

	llmFactory := llm.NewSessionFactory(cfg)

	reports := report.NewGenerator(store, registry, cfg.ResultsDir)
	orch := agent.NewOrchestrator(store, r, registry, func(ctx context.Context, studentCode, taskID string) {
		if repErr := reports.Generate(ctx, studentCode, taskID); repErr != nil {
			slog.Error("generate report failed", "student_code", studentCode, "task_id", taskID, "error", repErr)
		}
	})

	verifier, err := server.NewCodeVerifier(cfg.MaxBotInternalURL, cfg.InternalAPIToken, cfg.MaxBotDBPath)
	if err != nil {
		return fmt.Errorf("init code verifier: %w", err)
	}

	srv, err := server.New(cfg, store, orch, registry, llmFactory, reports, verifier)
	if err != nil {
		return fmt.Errorf("init http server: %w", err)
	}

	httpSrv := &http.Server{
		Addr:              cfg.ServerAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		slog.Info("gophercoach server listening", "addr", cfg.ServerAddr, "llm_provider", cfg.LLMProvider, "runner_mode", cfg.RunnerMode)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- fmt.Errorf("listen and serve: %w", err)
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := httpSrv.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("shutdown http server: %w", err)
		}
		return nil
	case err := <-errCh:
		return err
	}
}
