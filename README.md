# snip

[![CI](https://github.com/ChumelRamirez/snip/actions/workflows/ci.yml/badge.svg)](https://github.com/ChumelRamirez/snip/actions/workflows/ci.yml)

A small, production-minded URL shortener in Go. It uses only the standard library for HTTP, stores links in SQLite through a pure-Go driver, and ships as a ~10 MB distroless container.

```bash
$ curl -X POST localhost:8080/api/links -d '{"url":"https://go.dev/doc/effective_go","code":"effective-go"}'
{"code":"effective-go","url":"https://go.dev/doc/effective_go","clicks":0,"createdAt":"2026-12-17T04:28:31Z","shortUrl":"http://localhost:8080/effective-go"}

$ curl -i localhost:8080/effective-go
HTTP/1.1 302 Found
Location: https://go.dev/doc/effective_go
```

## Features

- Random 7-character codes from `crypto/rand` (62⁷ ≈ 3.5 trillion), or a custom code you choose
- Click counting with an atomic `UPDATE … RETURNING`
- Optional expiry (`expiresInHours`); expired links answer `410 Gone`
- **Per-client token bucket rate limiting** on link creation, with a `Retry-After` header
- URL validation: only absolute `http`/`https`, no `javascript:` links, no links back to the shortener itself
- Graceful shutdown on `SIGTERM`, structured JSON logs (`log/slog`), server timeouts

## Run it

```bash
go run ./cmd/snip                         # stores links in ./snip.db
# or
docker build -t snip . && docker run -p 8080:8080 -v snip-data:/data snip
```

| Variable | Default | Meaning |
|---|---|---|
| `PORT` | `8080` | Listen port |
| `BASE_URL` | `http://localhost:$PORT` | Public URL used to build `shortUrl` |
| `DB_PATH` | `snip.db` | SQLite file, or `:memory:` |
| `RATE_PER_SEC` | `1` | Tokens added per second per client |
| `RATE_BURST` | `10` | Bucket size (max burst) |
| `TRUST_PROXY` | `false` | Use `X-Forwarded-For` for the client IP. Only enable behind a proxy you control. |

## API

| Method | Path | Description |
|---|---|---|
| `POST` | `/api/links` | Body `{"url": "...", "code"?: "...", "expiresInHours"?: n}` → `201` |
| `GET` | `/api/links/{code}` | Link details and click count |
| `DELETE` | `/api/links/{code}` | Remove a link → `204` |
| `GET` | `/{code}` | `302` redirect to the target |
| `GET` | `/healthz` | Liveness check |

## Design notes

**Token bucket.** Each client IP gets a bucket of `RATE_BURST` tokens that refills at `RATE_PER_SEC`. Refilling is computed lazily from the time since the last request, so there are no timers per client, and a background sweep drops idle buckets so memory stays bounded. The limiter takes an injectable clock, which makes the tests exact instead of `time.Sleep`-based ([`ratelimit_test.go`](internal/ratelimit/ratelimit_test.go)).

**Why 302 and not 301?** Browsers cache a 301 permanently, so repeat visits would never reach the server: clicks wouldn't be counted and a deleted or expired link would keep working.

**Why SQLite?** One file, no server, and enough for a single instance. [`modernc.org/sqlite`](https://pkg.go.dev/modernc.org/sqlite) is a pure-Go port, so the build needs no C compiler and the binary is fully static. WAL mode lets reads run during writes. The `Store` interface has an in-memory implementation too, and both run through one shared test suite.

**Trusting `X-Forwarded-For`.** Any client can send that header, so reading it unconditionally would let anyone dodge the rate limiter by inventing IPs. It is only used when `TRUST_PROXY=true`.

## Project layout

```
cmd/snip/            main: config, wiring, graceful shutdown
internal/api/        HTTP handlers, validation, rate-limit middleware
internal/ratelimit/  token bucket limiter
internal/shortcode/  code generation and validation
internal/store/      Store interface, memory and SQLite implementations
```

## Tests

```bash
go test -race ./...
go test -bench=. ./internal/shortcode
```

CI checks formatting, runs `go vet` and the race-enabled tests, then builds the Docker image and smoke-tests the running container.

## License

[MIT](LICENSE)
