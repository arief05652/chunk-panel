set shell := ["bash", "-euo", "pipefail", "-c"]

default:
    @just --list

deps:
    go mod download
    npm ci

css:
    npm run build:css

css-watch:
    npm run dev:css

fmt:
    gofmt -w cmd internal

test:
    go test ./...

vet:
    go vet ./...

check: css test vet

build version="dev": css
    go build -ldflags "-X main.version={{version}}" -o chunk-panel ./cmd/panel

run: css
    go run ./cmd/panel serve

admin-create user="admin":
    go run ./cmd/panel admin create --username {{user}}

admin-reset-password user="admin":
    go run ./cmd/panel admin reset-password --username {{user}}

clean:
    rm -f chunk-panel
