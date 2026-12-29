.PHONY: up demo down

up: ## Build and start everything
	./scripts/up.sh

demo: ## Run the simulated devices against the running stack
	./scripts/demo.sh

down: ## Delete the cluster, LocalStack and local state
	./scripts/down.sh
