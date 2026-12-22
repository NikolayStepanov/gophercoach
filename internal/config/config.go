package config

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

// webhookSecretRegexp допускает секреты MAX Bot API: 5-256 символов [A-Za-z0-9_-].
var webhookSecretRegexp = regexp.MustCompile(`^[A-Za-z0-9_-]{5,256}$`)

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
	// StudentLintBlocking: линтер останавливает пайплайн до исправления замечаний (вердикт LF).
	StudentLintBlocking bool
	// SecurityCheck: задел под этап анализа безопасности; сейчас поддерживается только "ast".
	SecurityCheck string

	DBPath       string
	MaxBotDBPath string
	ResultsDir   string
	TasksDir     string

	MaxBotMode          string
	MaxBotToken         string
	MaxBotInternalAddr  string
	MaxBotWebhookURL    string
	MaxBotWebhookSecret string
	MaxBotWebhookAddr   string
	MaxRootCAPath       string
	ServerInternalURL   string
	MaxBotInternalURL   string
	TeacherMaxIDs       map[int64]bool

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

	// OpenAI-совместимые провайдеры с собственными ключами студентов.
	CloudRUBaseURL string
	CloudRUModel   string
	YandexBaseURL  string
	YandexModel    string
}

// Load читает конфигурацию из .env (если есть) и переменных окружения.
func Load() (*Config, error) {
	_ = godotenv.Load()

	cfg := &Config{
		ServerAddr:          getEnv("SERVER_ADDR", ":8080"),
		SessionSecret:       os.Getenv("SESSION_SECRET"),
		TeacherToken:        os.Getenv("TEACHER_TOKEN"),
		InternalAPIToken:    os.Getenv("INTERNAL_API_TOKEN"),
		RunnerMode:          getEnv("RUNNER_MODE", "local"),
		MaxConcurrent:       getEnvInt("MAX_CONCURRENT_CHECKS", 2),
		CheckTimeout:        time.Duration(getEnvInt("CHECK_TIMEOUT_SEC", 30)) * time.Second,
		StudentLintPath:     getEnv("STUDENT_LINT_PATH", "configs/student_golangci.yml"),
		StudentLintBlocking: getEnvBool("STUDENT_LINT_BLOCKING", true),
		SecurityCheck:       getEnv("SECURITY_CHECK", "ast"),
		DBPath:              getEnv("DB_PATH", "data/gophercoach.db"),
		MaxBotDBPath:        getEnv("MAXBOT_DB_PATH", "data/maxbot.db"),
		ResultsDir:          getEnv("RESULTS_DIR", "results"),
		TasksDir:            getEnv("TASKS_DIR", "testdata/tasks"),
		MaxBotMode:          getEnv("MAXBOT_MODE", "dev"),
		MaxBotToken:         os.Getenv("MAX_BOT_TOKEN"),
		MaxBotInternalAddr:  getEnv("MAXBOT_INTERNAL_ADDR", "127.0.0.1:8081"),
		MaxBotWebhookURL:    os.Getenv("MAX_WEBHOOK_URL"),
		MaxBotWebhookSecret: os.Getenv("MAX_WEBHOOK_SECRET"),
		MaxBotWebhookAddr:   getEnv("MAXBOT_WEBHOOK_ADDR", "127.0.0.1:8082"),
		MaxRootCAPath:       os.Getenv("MAX_ROOT_CA_PATH"),
		ServerInternalURL:   getEnv("SERVER_INTERNAL_URL", "http://127.0.0.1:8080"),
		MaxBotInternalURL:   getEnv("MAXBOT_INTERNAL_URL", "http://127.0.0.1:8081"),
		LLMProvider:         getEnv("LLM_PROVIDER", "mock"),
		GigaChatAuthKey:     os.Getenv("GIGACHAT_AUTH_KEY"),
		GigaChatScope:       getEnv("GIGACHAT_SCOPE", "GIGACHAT_API_PERS"),
		GigaChatModel:       getEnv("GIGACHAT_MODEL", "GigaChat"),
		GigaChatBaseURL:     getEnv("GIGACHAT_BASE_URL", "https://api.giga.chat/v1"),
		GigaChatAuthURL:     getEnv("GIGACHAT_AUTH_URL", "https://ngw.devices.sberbank.ru:9443/api/v2/oauth"),
		GigaChatCACert:      os.Getenv("GIGACHAT_CA_CERT"),
		OpenAIAPIKey:        os.Getenv("OPENAI_API_KEY"),
		OpenAIBaseURL:       getEnv("OPENAI_BASE_URL", "https://api.openai.com/v1"),
		OpenAIModel:         getEnv("OPENAI_MODEL", "gpt-4o-mini"),
		CloudRUBaseURL:      getEnv("CLOUDRU_BASE_URL", "https://foundation-models.api.cloud.ru/v1"),
		CloudRUModel:        getEnv("CLOUDRU_MODEL", "GigaChat/GigaChat-4-708B-A41"),
		YandexBaseURL:       getEnv("YANDEX_BASE_URL", "https://llm.api.cloud.yandex.net/v1"),
		YandexModel:         getEnv("YANDEX_MODEL", "yandexgpt/latest"),
		TeacherMaxIDs:       make(map[int64]bool),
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
	if c.SecurityCheck != "ast" {
		return fmt.Errorf("unsupported SECURITY_CHECK %q (supported: ast)", c.SecurityCheck)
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
	if c.MaxBotWebhookURL != "" && !webhookSecretRegexp.MatchString(c.MaxBotWebhookSecret) {
		return fmt.Errorf("MAX_WEBHOOK_SECRET must be 5-256 chars of [A-Za-z0-9_-] when MAX_WEBHOOK_URL is set")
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

func getEnvBool(key string, fallback bool) bool {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	parsed, err := strconv.ParseBool(v)
	if err != nil {
		return fallback
	}
	return parsed
}
