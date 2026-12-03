# TeamGuess – local development
# Frontend: http://localhost:1337 · API: http://localhost:8080

.PHONY: infra dev api web seed test e2e reset build

infra:            ## Start Postgres, Redis, Mailpit
	docker compose up -d

api:              ## Go API incl. worker (DEV_AUTH enabled)
	cd backend && DEV_AUTH=true go run ./cmd/server

web:              ## Next.js on port 1337
	cd web && pnpm dev

seed:             ## Create demo tenants (idempotent)
	cd backend && go run ./cmd/server seed

dev: infra seed   ## Start everything (API in background, web in foreground)
	cd backend && (DEV_AUTH=true go run ./cmd/server &) && cd ../web && npx -y pnpm@9.15.9 dev

test:             ## Backend tests (unit + RLS integration) + TypeScript check
	cd backend && go vet ./... && go test -p 1 ./...
	cd web && pnpm typecheck

e2e:              ## Playwright (mobile viewport) against the running app
	cd web && pnpm exec playwright test

reset:            ## Wipe the database and re-seed
	docker compose exec -T postgres psql -U teamguess -d teamguess -c "DROP SCHEMA public CASCADE; CREATE SCHEMA public; GRANT USAGE ON SCHEMA public TO teamguess_app;"
	docker compose exec -T redis redis-cli FLUSHALL
	$(MAKE) seed

build:            ## Build container images
	docker build -t teamguess-api ./backend
	docker build -t teamguess-web ./web
