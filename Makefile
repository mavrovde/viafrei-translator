.PHONY: test race integration models docs lint image image-models compare-images moved

test: ## unit tests
	go vet ./... && go test ./...

race: ## unit tests with the race detector
	go test -race ./...

integration: ## tests against PostGIS (needs Docker)
	scripts/integration.sh

models: ## the model server's tests and their mutants
	bash scripts/models.test.sh --mutations

docs: ## write docs/configuration.md from the settings
	go run ./cmd/viafrei-translator config docs > docs/configuration.md

lint: ## the linters CI runs
	go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0 run
	go run github.com/rhysd/actionlint/cmd/actionlint@v1.7.7

image: ## the service's image, and its smoke
	docker build -t viafrei-translator-service:local . && scripts/image-smoke.sh viafrei-translator-service:local

image-models: ## the model server's image (downloads several gigabytes)
	docker build --platform linux/amd64 -t viafrei-translator-models:local --build-context papers=. models && scripts/models-smoke.sh viafrei-translator-models:local

compare-images: ## the same texts through two models images: make -s compare-images OLD=... NEW=... > report.md
	@scripts/compare-images.sh "$(OLD)" "$(NEW)"

moved: ## what changed in viafrei-api since the move: make moved API=../viafrei-api [REF=origin/main]
	scripts/moved-since.sh $(API) $(or $(REF),origin/main)
