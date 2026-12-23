package storage

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"gophercoach/internal/runner"
)

func openTestStore(t *testing.T, path string) *Store {
	t.Helper()
	store, err := OpenApp(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func TestAttemptDetailsRoundTrip(t *testing.T) {
	store := openTestStore(t, filepath.Join(t.TempDir(), "app.db"))
	ctx := context.Background()

	if err := store.EnsureStudent(ctx, "SL-DETAIL"); err != nil {
		t.Fatal(err)
	}
	attemptID, err := store.CreateAttempt(ctx, &Attempt{
		StudentCode: "SL-DETAIL",
		TaskID:      "gradient_descent",
		Code:        "package main\n",
		Status:      runner.StatusChecking,
	})
	if err != nil {
		t.Fatal(err)
	}

	update := &AttemptUpdate{
		Status:      runner.StatusFailed,
		PassedTests: 1,
		TotalTests:  3,
		Output:      "тест 2: вывод не совпал с эталоном",
		LintWarnings: []runner.LintWarning{
			{Linter: "unused", Line: 4, Column: 2, Message: "func unused is unused"},
		},
		Details: runner.AttemptDetails{
			Stages: []runner.StageResult{
				{Name: "lint", Status: runner.StageOK},
				{Name: "compile", Status: runner.StageOK},
				{Name: "test", Status: runner.StageFailed, Detail: "1/3 тестов"},
			},
			FailedTestSources: []runner.FailedTestSource{
				{Name: "TestTwo", Source: "func TestTwo(t *testing.T) {}"},
			},
			FailedCases: []runner.FailedCase{
				{Index: 1, Name: "2", Input: "in\n", Expected: "out\n", Actual: "got\n"},
			},
		},
	}
	if updErr := store.UpdateAttempt(ctx, attemptID, update); updErr != nil {
		t.Fatal(updErr)
	}

	attempts, err := store.ListAttempts(ctx, "SL-DETAIL", "gradient_descent")
	if err != nil {
		t.Fatal(err)
	}
	if len(attempts) != 1 {
		t.Fatalf("expected 1 attempt, got %d", len(attempts))
	}
	got := attempts[0]
	if got.Status != runner.StatusFailed || got.PassedTests != 1 || got.TotalTests != 3 {
		t.Fatalf("unexpected attempt fields: %+v", got)
	}
	if len(got.LintWarnings) != 1 || got.LintWarnings[0].Linter != "unused" {
		t.Fatalf("lint warnings lost: %+v", got.LintWarnings)
	}
	if len(got.Details.Stages) != 3 || got.Details.Stages[2].Status != runner.StageFailed {
		t.Fatalf("stages lost: %+v", got.Details.Stages)
	}
	if len(got.Details.FailedTestSources) != 1 || got.Details.FailedTestSources[0].Name != "TestTwo" {
		t.Fatalf("failed test sources lost: %+v", got.Details.FailedTestSources)
	}
	if len(got.Details.FailedCases) != 1 || got.Details.FailedCases[0].Actual != "got\n" {
		t.Fatalf("failed cases lost: %+v", got.Details.FailedCases)
	}
	if got.CreatedAt.IsZero() || time.Since(got.CreatedAt) > time.Minute {
		t.Fatalf("suspicious created_at: %s", got.CreatedAt)
	}

	byID, err := store.GetAttempt(ctx, attemptID)
	if err != nil {
		t.Fatal(err)
	}
	if byID.ID != attemptID || byID.StudentCode != "SL-DETAIL" || len(byID.Details.FailedCases) != 1 {
		t.Fatalf("GetAttempt mismatch: %+v", byID)
	}
	if _, err := store.GetAttempt(ctx, 999999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestMigrationIsIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.db")
	store := openTestStore(t, path)
	if err := store.EnsureStudent(context.Background(), "SL-MIGR01"); err != nil {
		t.Fatal(err)
	}
	_ = store.Close()

	// Повторное открытие той же базы не должно падать на миграции колонки details.
	store2, err := OpenApp(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store2.Close() }()
	exists, err := store2.StudentExists(context.Background(), "SL-MIGR01")
	if err != nil || !exists {
		t.Fatalf("student lost after re-migration: exists=%v err=%v", exists, err)
	}
}

func TestUpdateAttemptNotFound(t *testing.T) {
	store := openTestStore(t, filepath.Join(t.TempDir(), "app.db"))
	err := store.UpdateAttempt(context.Background(), 999, &AttemptUpdate{Status: runner.StatusPassed})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}
