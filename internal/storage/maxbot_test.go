package storage

import (
	"context"
	"path/filepath"
	"testing"
)

func TestMaxBotStoreGetOrCreate(t *testing.T) {
	store, err := OpenMaxBot(filepath.Join(t.TempDir(), "maxbot.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	b1, err := store.GetOrCreate(ctx, 1001, "ivan", "Иван Тестовый")
	if err != nil {
		t.Fatal(err)
	}
	if !CodeRegexp.MatchString(b1.StudentCode) {
		t.Fatalf("invalid code format %q", b1.StudentCode)
	}

	b2, err := store.GetOrCreate(ctx, 1001, "ivan", "Иван Тестовый")
	if err != nil {
		t.Fatal(err)
	}
	if b2.StudentCode != b1.StudentCode {
		t.Fatalf("expected stable code %s, got %s", b1.StudentCode, b2.StudentCode)
	}

	b3, err := store.GetOrCreate(ctx, 1002, "petr", "Пётр Тестовый")
	if err != nil {
		t.Fatal(err)
	}
	if b3.StudentCode == b1.StudentCode {
		t.Fatalf("different users got the same code %s", b1.StudentCode)
	}

	exists, err := store.Exists(ctx, b1.StudentCode)
	if err != nil || !exists {
		t.Fatalf("expected code %s to exist, exists=%v err=%v", b1.StudentCode, exists, err)
	}
	exists, err = store.Exists(ctx, "SL-XXXXXX")
	if err != nil || exists {
		t.Fatalf("unexpected code exists=%v err=%v", exists, err)
	}
}
