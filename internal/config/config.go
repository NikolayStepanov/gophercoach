package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

// Config содержит настройки сервера, раннера, MAX-бота и LLM-провайдеров.
type Config struct {
	ServerAddr       string
	SessionSecret    string
	TeacherToken     string
	InternalAPIToken string

	RunnerMode      string
	MaxConcurrent   int
	CheckTimeout    time.Duration
	StudentLintPath string

	DBPath       string
	MaxBotDBPath string
	ResultsDir   string

	MaxBotMode         string
	MaxBotToken        string
	MaxBotInternalAddr string
	ServerInternalURL  string
	MaxBotInternalURL  string
	TeacherMaxIDs      map[int64]bool

	LLMProvider string

	GigaChatAuthKey string
	GigaChatScope   string
	GigaChatModel   string
	GigaChatBaseURL string
	GigaChatAuthURL string
	GigaChatCACert  string

	OpenAIAPIKey  string
	OpenAIBaseURL string
	OpenAIModel   string
}

// Load читает конфигурацию из .env (если есть) и переменных окружения.
func Load() (*Config, error) {
	_ = godotenv.Load()

	cfg := &Config{
		ServerAddr:         getEnv("SERVER_ADDR", ":8080"),
		SessionSecret:      os.Getenv("SESSION_SECRET"),
		TeacherToken:       os.Getenv("TEACHER_TOKEN"),
		InternalAPIToken:   os.Getenv("INTERNAL_API_TOKEN"),
		RunnerMode:         getEnv("RUNNER_MODE", "local"),
		MaxConcurrent:      getEnvInt("MAX_CONCURRENT_CHECKS", 2),
		CheckTimeout:       time.Duration(getEnvInt("CHECK_TIMEOUT_SEC", 30)) * time.Second,
		StudentLintPath:    getEnv("STUDENT_LINT_PATH", "configs/student_golangci.yml"),
		DBPath:             getEnv("DB_PATH", "data/socratlab.db"),
		MaxBotDBPath:       getEnv("MAXBOT_DB_PATH", "data/maxbot.db"),
		ResultsDir:         getEnv("RESULTS_DIR", "results"),
		MaxBotMode:         getEnv("MAXBOT_MODE", "dev"),
		MaxBotToken:        os.Getenv("MAX_BOT_TOKEN"),
		MaxBotInternalAddr: getEnv("MAXBOT_INTERNAL_ADDR", "127.0.0.1:8081"),
		ServerInternalURL:  getEnv("SERVER_INTERNAL_URL", "http://127.0.0.1:8080"),
		MaxBotInternalURL:  getEnv("MAXBOT_INTERNAL_URL", "http://127.0.0.1:8081"),
		LLMProvider:        getEnv("LLM_PROVIDER", "mock"),
		GigaChatAuthKey:    os.Getenv("GIGACHAT_AUTH_KEY"),
		GigaChatScope:      getEnv("GIGACHAT_SCOPE", "GIGACHAT_API_PERS"),
		GigaChatModel:      getEnv("GIGACHAT_MODEL", "GigaChat"),
		GigaChatBaseURL:    getEnv("GIGACHAT_BASE_URL", "https://api.giga.chat/v1"),
		GigaChatAuthURL:    getEnv("GIGACHAT_AUTH_URL", "https://ngw.devices.sberbank.ru:9443/api/v2/oauth"),
		GigaChatCACert:     os.Getenv("GIGACHAT_CA_CERT"),
		OpenAIAPIKey:       os.Getenv("OPENAI_API_KEY"),
		OpenAIBaseURL:      getEnv("OPENAI_BASE_URL", "https://api.openai.com/v1"),
		OpenAIModel:        getEnv("OPENAI_MODEL", "gpt-4o-mini"),
		TeacherMaxIDs:      make(map[int64]bool),
	}

	for part := range strings.SplitSeq(os.Getenv("TEACHER_MAX_IDS"), ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		id, err := strconv.ParseInt(part, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid TEACHER_MAX_IDS entry %q: %w", part, err)
		}
		cfg.TeacherMaxIDs[id] = true
	}

	return cfg, nil
}

// ValidateServer проверяет обязательные секреты для запуска веб-сервера.
func (c *Config) ValidateServer() error {
	if c.SessionSecret == "" || c.TeacherToken == "" || c.InternalAPIToken == "" {
		return fmt.Errorf("SESSION_SECRET, TEACHER_TOKEN and INTERNAL_API_TOKEN must be set")
	}
	return nil
}

// ValidateMaxBot проверяет обязательные настройки для запуска MAX-бота.
func (c *Config) ValidateMaxBot() error {
	if c.InternalAPIToken == "" {
		return fmt.Errorf("INTERNAL_API_TOKEN must be set")
	}
	if c.MaxBotMode == "api" && c.MaxBotToken == "" {
		return fmt.Errorf("MAX_BOT_TOKEN is required when MAXBOT_MODE=api")
	}
	return nil
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return n
}
