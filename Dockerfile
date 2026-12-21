FROM golang:1.27.5-alpine AS build

RUN apk add --no-cache gcc musl-dev

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/server ./cmd/server && \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/maxbot ./cmd/maxbot

FROM golang:1.27.5-alpine AS server

RUN apk add --no-cache ca-certificates && adduser -D -u 10001 app
COPY --from=golangci/golangci-lint:v2.15.0-alpine /usr/bin/golangci-lint /usr/local/bin/golangci-lint

WORKDIR /app
COPY --from=build /out/server /app/server
COPY configs/student_golangci.yml /app/configs/student_golangci.yml

RUN mkdir -p /app/data /app/results && chown -R app:app /app
USER app

ENV SERVER_ADDR=:8080 \
    RUNNER_MODE=local \
    STUDENT_LINT_PATH=/app/configs/student_golangci.yml

EXPOSE 8080
HEALTHCHECK --interval=15s --timeout=3s --start-period=5s \
    CMD wget -qO- http://127.0.0.1:8080/healthz || exit 1

ENTRYPOINT ["/app/server"]

FROM alpine:3.21 AS maxbot

RUN apk add --no-cache ca-certificates && adduser -D -u 10001 app

# Корневой сертификат Минцифры: platform-api2.max.ru им не подписан в стандартных Alpine-образах.
COPY configs/certs/russian_trusted_root_ca.pem /usr/local/share/ca-certificates/russian_trusted_root_ca.crt
RUN update-ca-certificates

WORKDIR /app
COPY --from=build /out/maxbot /app/maxbot

RUN mkdir -p /app/data && chown -R app:app /app
USER app

EXPOSE 8081
HEALTHCHECK --interval=15s --timeout=3s --start-period=5s \
    CMD wget -qO- http://127.0.0.1:8081/healthz || exit 1

ENTRYPOINT ["/app/maxbot"]
