.PHONY: dev test measure

# Settings → Extensions → Develop in Servera gives you both of them.
dev: ## Run it here against your own Servera
	@test -n "$$SERVERA_EXTENSION_URL" -a -n "$$SERVERA_EXTENSION_TOKEN" || { echo "Set SERVERA_EXTENSION_URL and SERVERA_EXTENSION_TOKEN"; exit 1; }
	@mkdir -p data
	DATA_DIR=data go run .

test:
	go vet ./...
	go test -race ./...

measure: ## Its memory after 100,000 lines
	SERVERA_MEASURE=1 go test ./internal/servera -run TestMemory -v
