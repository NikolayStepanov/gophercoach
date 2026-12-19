package privacy

import (
	"bytes"
	"fmt"
	"go/format"
	"go/parser"
	"go/token"
	"regexp"
	"strings"
)

var (
	reStudentCode = regexp.MustCompile(`\bSL-[A-Z0-9]{6}\b`)
	reEmail       = regexp.MustCompile(`[a-zA-Z0-9._%+\-]+@[a-zA-Z0-9.\-]+\.[a-zA-Z]{2,}`)
	rePhone       = regexp.MustCompile(`(?:^|[^\d.])(?:\+7|8)[\s\-]*\(?\d{3}\)?[\s\-]*\d{3}[\s\-]*\d{2}[\s\-]*\d{2}(?:$|[^\d])`)
	reMention     = regexp.MustCompile(`@[a-zA-Z0-9_]{3,}`)
	reWinPath     = regexp.MustCompile(`(?i)[A-Z]:\\Users\\[^\\\s"']+`)
	reUnixPath    = regexp.MustCompile(`/(?:home|Users)/[^/\s"']+`)
	reFIO         = regexp.MustCompile(`[А-ЯЁ][а-яё]+\s+[А-ЯЁ][а-яё]+\s+[А-ЯЁ][а-яё]+(?:вич|вна|ич|на)`)
	reLabeledName = regexp.MustCompile(`(?i)(студент|фио|ученик|автор)\s*:\s*[А-ЯЁ][а-яё]+(?:\s+[А-ЯЁ][а-яё]+){0,2}`)
	reAPIKey      = regexp.MustCompile(`\b(?:sk-(?:or-v1-)?[A-Za-z0-9_-]{16,}|sk-proj-[A-Za-z0-9_-]{16,})\b`)
)

// Sanitize маскирует персональные данные и учебные идентификаторы в произвольном тексте.
func Sanitize(text string) string {
	if text == "" {
		return ""
	}
	s := text
	s = reStudentCode.ReplaceAllString(s, "[STUDENT_ID]")
	s = reAPIKey.ReplaceAllString(s, "[API_KEY]")
	s = reEmail.ReplaceAllString(s, "[EMAIL]")
	s = rePhone.ReplaceAllString(s, " [PHONE]")
	s = reWinPath.ReplaceAllString(s, `[USER_PATH]`)
	s = reUnixPath.ReplaceAllString(s, "[USER_PATH]")
	s = reMention.ReplaceAllString(s, "[USERNAME]")
	s = reFIO.ReplaceAllString(s, "[NAME]")
	s = reLabeledName.ReplaceAllString(s, "$1: [NAME]")
	return s
}

// SanitizeCode удаляет комментарии из Go-кода и маскирует персональные данные.
func SanitizeCode(code string) string {
	if code == "" {
		return ""
	}
	withoutComments, err := stripGoComments(code)
	if err != nil {
		withoutComments = stripCommentsFallback(code)
	}
	return Sanitize(withoutComments)
}

func stripGoComments(code string) (string, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "solution.go", code, parser.ParseComments|parser.AllErrors)
	if err != nil {
		return "", fmt.Errorf("parse go code: %w", err)
	}
	file.Comments = nil
	var buf bytes.Buffer
	if err := format.Node(&buf, fset, file); err != nil {
		return "", fmt.Errorf("format go code: %w", err)
	}
	return buf.String(), nil
}

func stripCommentsFallback(code string) string {
	lines := strings.Split(code, "\n")
	out := make([]string, 0, len(lines))
	inBlock := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if inBlock {
			if idx := strings.Index(trimmed, "*/"); idx >= 0 {
				inBlock = false
				trimmed = strings.TrimSpace(trimmed[idx+2:])
			} else {
				continue
			}
		}
		if strings.HasPrefix(trimmed, "/*") {
			if idx := strings.Index(trimmed[2:], "*/"); idx >= 0 {
				trimmed = strings.TrimSpace(trimmed[idx+4:])
			} else {
				inBlock = true
				continue
			}
		}
		if idx := strings.Index(trimmed, "//"); idx >= 0 {
			trimmed = trimmed[:idx]
		}
		out = append(out, trimmed)
	}
	return strings.Join(out, "\n")
}
