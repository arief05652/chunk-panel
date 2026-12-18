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

js:
    npm run build:js

js-watch:
    npm run dev:js

fmt:
    gofmt -w cmd internal

test:
    go test ./...

vet:
    go vet ./...

installer-test:
    bash tests/installer_test.sh

check: css js test vet installer-test

build version="dev": css js
    go build -ldflags "-X main.version={{version}}" -o chunk-panel ./cmd/panel

run: css js
    go run ./cmd/panel serve

dev:
    DEV_MODE=1 go tool air -c .air.toml

admin-create user="admin":
    go run ./cmd/panel admin create --username {{user}}

admin-reset-password user="admin":
    go run ./cmd/panel admin reset-password --username {{user}}

clean:
    rm -rf tmp chunk-panel
