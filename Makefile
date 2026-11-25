SPRITE ?= omnidelta-main
APP    := /home/sprite/omnidelta

# npm writes this file on every install, so it is newer than the lockfile
# exactly when the installed packages are current.
WEB_DEPS := web/node_modules/.package-lock.json

.PHONY: types web test run deploy doctor logs

$(WEB_DEPS): web/package-lock.json
	cd web && npm ci

# Regenerate the TypeScript API types from the Go structs.
types:
	go tool tygo generate

# Build the web app into internal/ui/dist, which the binary embeds.
web: $(WEB_DEPS)
	cd web && npm run build

test: $(WEB_DEPS)
	./scripts/check-types.sh
	go vet ./...
	go test ./...
	cd web && npm test && npm run build

run: web
	go run ./cmd/omnidelta serve -addr :8080 -data ./data

deploy: test
	SPRITE=$(SPRITE) ./scripts/deploy.sh

doctor:
	sprite exec --no-stdin -s $(SPRITE) -- $(APP)/bin/omnidelta doctor -secrets $(APP)/secrets

logs:
	sprite exec --no-stdin -s $(SPRITE) -- tail -n 50 /.sprite/logs/services/omnidelta.log
