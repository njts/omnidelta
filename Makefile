SPRITE ?= omnidelta-main
APP    := /home/sprite/omnidelta

.PHONY: test run deploy doctor logs

test:
	go vet ./...
	go test ./...

run:
	go run ./cmd/omnidelta serve -addr :8080 -data ./data

deploy: test
	SPRITE=$(SPRITE) ./scripts/deploy.sh

doctor:
	sprite exec --no-stdin -s $(SPRITE) -- $(APP)/bin/omnidelta doctor -secrets $(APP)/secrets

logs:
	sprite exec --no-stdin -s $(SPRITE) -- tail -n 50 /.sprite/logs/services/omnidelta.log
