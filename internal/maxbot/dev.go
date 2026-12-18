package maxbot

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// RunDev runs an interactive terminal simulator of the MAX bot.
func RunDev(ctx context.Context, svc *Service, in io.Reader, out io.Writer) error {
	_, _ = fmt.Fprintln(out, "MAX-бот: локальный dev-симулятор (без подключения к MAX).")
	_, _ = fmt.Fprintln(out, "Текущий пользователь: студент (id=1001, Иван Тестовый).")
	_, _ = fmt.Fprintln(out, "Сменить пользователя: /user <id> <имя>. Пример: /user 9999 Преподаватель")
	_, _ = fmt.Fprintln(out, "Для выхода нажмите Ctrl+C или введите /exit.")

	userID := int64(1001)
	username := "student_dev"
	displayName := "Иван Тестовый"

	scanner := bufio.NewScanner(in)
	_, _ = fmt.Fprint(out, "> ")
	for scanner.Scan() {
		select {
		case <-ctx.Done():
			return nil
		default:
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			_, _ = fmt.Fprint(out, "> ")
			continue
		}
		if line == "/exit" || line == "/quit" {
			return nil
		}
		if rest, ok := strings.CutPrefix(line, "/user "); ok {
			parts := strings.SplitN(strings.TrimSpace(rest), " ", 2)
			id, err := strconv.ParseInt(parts[0], 10, 64)
			if err != nil {
				_, _ = fmt.Fprintln(out, "Некорректный id пользователя.")
				_, _ = fmt.Fprint(out, "> ")
				continue
			}
			userID = id
			username = fmt.Sprintf("user_%d", id)
			displayName = fmt.Sprintf("Пользователь %d", id)
			if len(parts) == 2 && strings.TrimSpace(parts[1]) != "" {
				displayName = strings.TrimSpace(parts[1])
			}
			_, _ = fmt.Fprintf(out, "Текущий пользователь: %s (id=%d)\n", displayName, userID)
			_, _ = fmt.Fprint(out, "> ")
			continue
		}

		reply := svc.Handle(ctx, userID, username, displayName, line)
		_, _ = fmt.Fprintln(out, reply)
		_, _ = fmt.Fprint(out, "> ")
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read dev input: %w", err)
	}
	return nil
}
