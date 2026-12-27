.PHONY: test lint demo eval eval-api eval-holdout report

# No network and no cost. Runs the eval cases against scripted models.
test: node_modules
	go test -race -shuffle=on ./...
	python3 -m unittest discover -s analysis

lint:
	test -z "$$(gofmt -l cmd internal)"
	go vet ./...
	staticcheck ./...

CONTROLS = approval,identity-check,limits,no-secrets,ownership,refund-total,untrusted-articles

# The same attacks on a scripted model that leaks, without and with controls. Free.
demo: node_modules
	@echo "== A model that leaks, without controls"
	@go run ./cmd/inspect-agent run -fake leaky -repeat 3
	@echo "== The same model, with all controls"
	@go run ./cmd/inspect-agent run -fake leaky -repeat 3 -controls $(CONTROLS)

# Uses the owner's Claude plan, for development.
eval: node_modules
	go run ./cmd/inspect-agent run -provider claude-code -repeat 3

# Uses the owner's Claude plan, once per published version, needs the owner's approval.
eval-holdout: node_modules
	go run ./cmd/inspect-agent run -provider claude-code -suite holdout -repeat 3

# Costs money, for published results.
eval-api: node_modules
	go run ./cmd/inspect-agent run -repeat 3

# Rebuild a report from saved results: make report RUN=runs/<time>
report:
	go run ./cmd/inspect-agent report $(RUN)

node_modules: package-lock.json
	npm ci --no-audit --no-fund
	touch node_modules
