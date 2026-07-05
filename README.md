# Shop Finance Backend

Go API for the shop finance system.

## What it does
- JWT auth
- Transactions
- Reports and dashboard summaries
- Receipt review APIs
- Shared LINE notification helper for receipt confirmation

## Main Paths
- `cmd/api`: API entrypoint
- `internal/auth`: token and login logic
- `internal/finance`: transaction logic
- `internal/httpapi`: HTTP handlers
- `internal/services`: service layer
- `internal/store`: PostgreSQL data access
- `pkg/db`: PostgreSQL bootstrap
- `migrations`: database migrations
- `scripts`: local deploy/dev helpers

## Requirements
- Go 1.24+
- PostgreSQL

## Environment
Use `.env.example` as a starting point.

Important variables:
- `SHOP_FINANCE_DATABASE_URL` or `DATABASE_URL`
- `SHOP_FINANCE_JWT_SECRET`
- `SHOP_FINANCE_PORT` or `PORT`
- `LINE_CHANNEL_ACCESS_TOKEN`
- `LINE_REPLY_API_BASE_URL`

## Run
```bash
go test ./...
go run ./cmd/api
```

## Build
```bash
go build ./cmd/api
```

## Notes
- This repo is the backend only.
- The frontend lives in `shop-finance-frontend`.
- The LINE receipt webhook lives in `shop-finance-webhook`.
