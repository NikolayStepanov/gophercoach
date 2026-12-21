#!/usr/bin/env bash
# Shared environment helpers. Safe to source from both bash and POSIX sh (MSYS make).

if [ -z "${GOPHERCOACH_ENV_LOADED:-}" ]; then
  GOPHERCOACH_ENV_LOADED=1

  to_native_path() {
    if command -v cygpath >/dev/null 2>&1; then
      cygpath -m "$1"
    else
      printf '%s' "$1"
    fi
  }

  # MSYS2/MinGW make strips USERPROFILE and resets HOME to /home/<user>, which Git's
  # cygpath maps to <Git>/home. Re-read HOME from a fresh bash login environment.
  if [ -z "${USERPROFILE:-}" ] && { [ -z "${HOME:-}" ] || [ "${HOME#"/home"}" != "$HOME" ]; } && command -v bash >/dev/null 2>&1; then
    detected_home="$(bash -c 'printf %s "$HOME"' 2>/dev/null || true)"
    if [ -n "$detected_home" ] && [ "$detected_home" != "$HOME" ]; then
      HOME="$detected_home"
      export HOME
    fi
  fi

  # MSYS2/MinGW make strips USERPROFILE and LocalAppData from child processes.
  if [ -z "${TEMP:-}" ] && [ -d "$HOME/AppData/Local/Temp" ]; then
    TEMP="$(to_native_path "$HOME/AppData/Local/Temp")"
    export TEMP
    TMP="$TEMP"
    export TMP
  fi
  if [ -z "${GOPATH:-}" ]; then
    GOPATH="$(to_native_path "$HOME/go")"
    export GOPATH
  fi
  if [ -z "${GOMODCACHE:-}" ]; then
    GOMODCACHE="$GOPATH/pkg/mod"
    export GOMODCACHE
  fi
  if [ -z "${GOCACHE:-}" ]; then
    GOCACHE="$(to_native_path "$HOME/.cache/go-build")"
    export GOCACHE
  fi
  if [ -z "${GOLANGCI_LINT_CACHE:-}" ]; then
    GOLANGCI_LINT_CACHE="$GOCACHE/golangci-lint"
    export GOLANGCI_LINT_CACHE
  fi

  find_chrome() {
    if [ -n "${CHROME_BIN:-}" ] && [ -x "$CHROME_BIN" ]; then
      printf '%s' "$CHROME_BIN"
      return 0
    fi
    for candidate in \
      "/c/Program Files/Google/Chrome/Application/chrome.exe" \
      "/c/Program Files (x86)/Google/Chrome/Application/chrome.exe" \
      "/c/Program Files/Chromium/Application/chrome.exe" \
      "/c/Program Files (x86)/Microsoft/Edge/Application/msedge.exe" \
      "/c/Program Files/Microsoft/Edge/Application/msedge.exe" \
      "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"; do
      if [ -x "$candidate" ]; then
        printf '%s' "$candidate"
        return 0
      fi
    done
    for name in google-chrome google-chrome-stable chromium chromium-browser microsoft-edge; do
      if command -v "$name" >/dev/null 2>&1; then
        command -v "$name"
        return 0
      fi
    done
    return 1
  }

  find_python() {
    if [ -n "${PYTHON_BIN:-}" ] && command -v "$PYTHON_BIN" >/dev/null 2>&1; then
      printf '%s' "$PYTHON_BIN"
      return 0
    fi
    for name in python3 python; do
      if command -v "$name" >/dev/null 2>&1; then
        command -v "$name"
        return 0
      fi
    done
    return 1
  }
fi
