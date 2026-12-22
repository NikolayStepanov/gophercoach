package runner

import (
	"bufio"
	"bytes"
	"encoding/json"
	"strings"
)

type testEvent struct {
	Action  string  `json:"Action"`
	Test    string  `json:"Test"`
	Elapsed float64 `json:"Elapsed"`
	Output  string  `json:"Output"`
}

// parseGoTestJSON разбирает поток событий `go test -json` и дополнительно
// сообщает, компилировался ли тестовый бинарник и аварийно ли он завершился.
func parseGoTestJSON(raw []byte) (passed int, failed []string, output string, compiled, crashed bool) {
	compiled = true
	var logBuf strings.Builder
	seen := make(map[string]bool)
	failedSet := make(map[string]bool)

	scanner := bufio.NewScanner(bytes.NewReader(raw))
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := scanner.Bytes()
		var ev testEvent
		if err := json.Unmarshal(line, &ev); err != nil {
			logBuf.Write(line)
			logBuf.WriteByte('\n')
			continue
		}
		if ev.Test == "" {
			if strings.Contains(ev.Output, "build failed") || strings.Contains(ev.Output, "setup failed") {
				compiled = false
			}
			if ev.Action == "output" {
				logBuf.WriteString(ev.Output)
			}
			continue
		}
		switch ev.Action {
		case "pass":
			if !seen[ev.Test] {
				seen[ev.Test] = true
				passed++
			}
		case "fail":
			if !failedSet[ev.Test] {
				failedSet[ev.Test] = true
				failed = append(failed, ev.Test)
			}
		case "output":
			logBuf.WriteString(ev.Output)
		}
	}
	logOut := logBuf.String()
	crashed = strings.Contains(logOut, "panic:") || strings.Contains(logOut, "fatal error:")
	return passed, failed, logOut, compiled, crashed
}

type lintReport struct {
	Issues []struct {
		FromLinter string `json:"FromLinter"`
		Text       string `json:"Text"`
		Pos        struct {
			Line   int `json:"Line"`
			Column int `json:"Column"`
		} `json:"Pos"`
	} `json:"Issues"`
}

func parseLintJSON(raw []byte) []LintWarning {
	start := bytes.IndexByte(raw, '{')
	if start < 0 {
		return nil
	}
	var report lintReport
	if err := json.NewDecoder(bytes.NewReader(raw[start:])).Decode(&report); err != nil {
		return nil
	}
	out := make([]LintWarning, 0, len(report.Issues))
	for _, issue := range report.Issues {
		out = append(out, LintWarning{
			Linter:  issue.FromLinter,
			Line:    issue.Pos.Line,
			Column:  issue.Pos.Column,
			Message: issue.Text,
		})
	}
	return out
}
