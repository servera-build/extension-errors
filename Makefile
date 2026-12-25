.PHONY: dev test image-test measure

# README.md says where the address and the token come from.
dev: ## Run it here against your own Servera
	@test -n "$$SERVERA_EXTENSION_URL" -a -n "$$SERVERA_EXTENSION_TOKEN" || { echo "Set SERVERA_EXTENSION_URL and SERVERA_EXTENSION_TOKEN"; exit 1; }
	@mkdir -p data
	DATA_DIR=data go run .

test: ## With a Servera made for tests
	go vet ./...
	go test -race ./...

image-test: ## Build the image and run it against the same (Linux)
	docker build -t extension-errors:test .
	IMAGE=extension-errors:test go test -count=1 -run TestImage -v ./internal/servera

measure: ## Its memory after 100,000 lines
	SERVERA_MEASURE=1 go test ./internal/servera -run TestMemory -v
