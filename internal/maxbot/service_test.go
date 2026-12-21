package maxbot

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"gophercoach/internal/storage"
)

func setupService(t *testing.T) (*Service, *storage.MaxBotStore) {
	t.Helper()
	store, err := storage.OpenMaxBot(filepath.Join(t.TempDir(), "maxbot.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	teachers := map[int64]bool{9999: true}
	return NewService(store, teachers, "http://127.0.0.1:0", "secret-token"), store
}

func TestServiceStudentFlow(t *testing.T) {
	svc, _ := setupService(t)
	ctx := context.Background()

	reply := svc.Handle(ctx, 1001, "ivan", "Иван Тестовый", "/start")
	if !strings.Contains(reply, "SL-") {
		t.Fatalf("expected code in /start reply, got: %s", reply)
	}
	code := strings.TrimSpace(strings.Split(strings.Split(reply, "SL-")[1], "\n")[0])
	code = "SL-" + code

	replyAgain := svc.Handle(ctx, 1001, "ivan", "Иван Тестовый", "/id")
	if !strings.Contains(replyAgain, code) {
		t.Fatalf("/id returned different code: %s", replyAgain)
	}

	if got := svc.Handle(ctx, 1001, "ivan", "Иван Тестовый", "/who "+code); !strings.Contains(got, "только преподавателю") {
		t.Fatalf("student must not access /who, got: %s", got)
	}
	if got := svc.Handle(ctx, 1001, "ivan", "Иван Тестовый", "/report "+code); !strings.Contains(got, "только преподавателю") {
		t.Fatalf("student must not access /report, got: %s", got)
	}
}

func TestServiceTeacherCommands(t *testing.T) {
	svc, _ := setupService(t)
	ctx := context.Background()

	startReply := svc.Handle(ctx, 1001, "ivan", "Иван Тестовый", "/start")
	code := "SL-" + strings.TrimSpace(strings.Split(strings.Split(startReply, "SL-")[1], "\n")[0])

	who := svc.Handle(ctx, 9999, "teacher", "Преподаватель", "/who "+code)
	if !strings.Contains(who, "Иван Тестовый") || !strings.Contains(who, "1001") {
		t.Fatalf("unexpected /who reply: %s", who)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Internal-Token") != "secret-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(studentSummary{
			StudentCode: code,
			LabID:       "gradient_descent",
			Status:      "passed",
			Attempts:    3,
			PassedTests: 5,
			TotalTests:  5,
			Grade:       "5",
		})
	}))
	defer srv.Close()
	svc.serverURL = srv.URL

	report := svc.Handle(ctx, 9999, "teacher", "Преподаватель", "/report "+code)
	if !strings.Contains(report, "passed") || !strings.Contains(report, "Оценка преподавателя: 5") {
		t.Fatalf("unexpected /report reply: %s", report)
	}
}

func TestInternalCodesEndpoint(t *testing.T) {
	svc, store := setupService(t)
	ctx := context.Background()
	binding, err := store.GetOrCreate(ctx, 1001, "ivan", "Иван Тестовый")
	if err != nil {
		t.Fatal(err)
	}

	h := NewInternalHandler(store, "secret-token")

	req := httptest.NewRequest(http.MethodGet, "/internal/codes/"+binding.StudentCode, http.NoBody)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("without token got %d, want 401", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/internal/codes/"+binding.StudentCode, http.NoBody)
	req.Header.Set("X-Internal-Token", "secret-token")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("with token got %d, want 200", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/internal/codes/SL-XXXXXX", http.NoBody)
	req.Header.Set("X-Internal-Token", "secret-token")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown code got %d, want 404", rec.Code)
	}
	_ = svc
}
