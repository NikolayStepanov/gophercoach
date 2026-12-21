package maxbot

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/max-messenger/maxbot"

	"gophercoach/internal/config"
)

const maxAPIBaseURL = "https://platform-api2.max.ru"

// RunMax connects the command service to the MAX Bot API.
func RunMax(ctx context.Context, cfg *config.Config, svc *Service) error {
	opts := []maxbot.Opt{
		maxbot.WithBaseURL(maxAPIBaseURL),
		maxbot.WithErrorHandle(func(err error, _ maxbot.Context) {
			slog.Error("max bot error", "error", err)
		}),
	}
	if cfg.MaxRootCAPath != "" {
		httpClient, err := newTrustedHTTPClient(cfg.MaxRootCAPath)
		if err != nil {
			return fmt.Errorf("init trusted http client: %w", err)
		}
		opts = append(opts, maxbot.WithHTTPClient(httpClient))
	}
	if cfg.MaxBotWebhookURL != "" {
		opts = append(opts, maxbot.WithWebhook(cfg.MaxBotWebhookURL, cfg.MaxBotWebhookSecret, nil))
	}

	bot, err := maxbot.NewApi(cfg.MaxBotToken, opts...)
	if err != nil {
		return fmt.Errorf("init max bot: %w", err)
	}

	registerHandlers(bot, svc)

	go func() {
		<-ctx.Done()
		bot.Stop()
	}()

	if cfg.MaxBotWebhookURL != "" {
		slog.Info("starting MAX bot in webhook mode", "url", cfg.MaxBotWebhookURL)
		return runWebhookServer(ctx, cfg.MaxBotWebhookAddr, cfg.MaxBotWebhookSecret, bot.WebhookHandler())
	}

	slog.Info("starting MAX bot in API mode", "base_url", maxAPIBaseURL)
	bot.Start()
	return nil
}

func registerHandlers(bot *maxbot.Api, svc *Service) {
	handler := func(c maxbot.Context) error {
		u := c.Update()
		text := ""
		if u.Message != nil {
			text = u.Message.Body.Text
		}
		username, displayName := "", ""
		if u.User != nil {
			username = u.User.Username
			displayName = strings.TrimSpace(u.User.FirstName + " " + u.User.LastName)
			if displayName == "" {
				displayName = u.User.Name
			}
		}
		userID := u.UserID
		if userID == 0 && u.User != nil {
			userID = u.User.UserID
		}
		reply := svc.Handle(c.Context(), userID, username, displayName, text)
		return c.Reply(reply)
	}

	startHandler := func(c maxbot.Context) error {
		u := c.Update()
		username, displayName := "", ""
		if u.User != nil {
			username = u.User.Username
			displayName = strings.TrimSpace(u.User.FirstName + " " + u.User.LastName)
		}
		userID := u.UserID
		if userID == 0 && u.User != nil {
			userID = u.User.UserID
		}
		return c.Reply(svc.Handle(c.Context(), userID, username, displayName, "/start"))
	}

	bot.Handle("/start", handler)
	bot.Handle("/id", handler)
	bot.Handle("/who", handler)
	bot.Handle("/report", handler)
	bot.Handle("/help", handler)
	bot.Handle(maxbot.OnBotStarted, startHandler)
	bot.Handle(maxbot.OnMessageCreated, handler)
}
