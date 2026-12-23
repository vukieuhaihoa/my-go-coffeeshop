PRODUCT_CONFIG_PATH ?= cmd/product/config.yml
PROXY_CONFIG_PATH ?= cmd/proxy/config.yml
COUNTER_CONFIG_PATH ?= cmd/counter/config.yml
RABBITMQ_TEST_URL ?= amqp://guest:guest@localhost:5672/
BARISTA_CONFIG_PATH ?= cmd/barista/config.yml
KITCHEN_CONFIG_PATH ?= cmd/kitchen/config.yml
WEB_CONFIG_PATH ?= cmd/web/config.yml
E2E_WEB_URL ?= http://localhost:8888

# Mật khẩu Postgres chỉ nằm trong .env (không commit). Đọc .env để có POSTGRES_USER, POSTGRES_DB, POSTGRES_PASSWORD,
# rồi đưa mật khẩu cho driver qua biến môi trường PGPASSWORD. Dấu - trước include: không có .env thì bỏ qua.
-include .env
export PGPASSWORD = $(POSTGRES_PASSWORD)
POSTGRES_TEST_URL ?= postgres://$(POSTGRES_USER)@localhost:5432/$(POSTGRES_DB)?sslmode=disable

.PHONY: run-web build-web
run-web:
	go run ./cmd/web/ -config $(WEB_CONFIG_PATH)

build-web:
	go build -o bin/web ./cmd/web

.PHONY: run-kitchen build-kitchen
run-kitchen:
	go run ./cmd/kitchen/ -config $(KITCHEN_CONFIG_PATH)

build-kitchen:
	go build -o bin/kitchen ./cmd/kitchen

.PHONY: run-barista build-barista
run-barista:
	go run ./cmd/barista/ -config $(BARISTA_CONFIG_PATH)

build-barista:
	go build -o bin/barista ./cmd/barista

.PHONY: run-product build-product 
run-product:
	go run ./cmd/product/ -config $(PRODUCT_CONFIG_PATH)

build-product:
	go build -o bin/product ./cmd/product

.PHONY: run-counter build-counter
run-counter:
	go run ./cmd/counter/ -config $(COUNTER_CONFIG_PATH)

build-counter:
	go build -o bin/counter ./cmd/counter

.PHONY: run-proxy build-proxy
run-proxy:
	go run ./cmd/proxy/ -config $(PROXY_CONFIG_PATH)

build-proxy:
	go build -o bin/proxy ./cmd/proxy

.PHONY: tidy lint fmt test test-integration cover-integration test-e2e
tidy:
	go mod tidy

lint:
	golangci-lint run ./...

# chạy gofumpt và goimports theo .golangci.yml
fmt:
	golangci-lint fmt ./...

test:
	go test -v -race -cover ./...

# cần cả hệ thống đang chạy: docker compose up -d --build
test-e2e:
	E2E_WEB_URL=$(E2E_WEB_URL) go test -count=1 -v ./test/e2e/

# cần RabbitMQ và Postgres đang chạy: docker compose up -d --wait rabbitmq postgres
# không cần tạo bảng trước: test tự chạy migration (store.Migrate)
test-integration:
	POSTGRES_TEST_URL='$(POSTGRES_TEST_URL)' go test -race -cover -count=1 ./pkg/postgres/ ./internal/counter/store/ ./internal/barista/store/ ./internal/kitchen/store/
	RABBITMQ_TEST_URL=$(RABBITMQ_TEST_URL) POSTGRES_TEST_URL='$(POSTGRES_TEST_URL)' go test -race -cover -count=1 ./internal/counter/app/ ./internal/barista/app/ ./internal/kitchen/app/
	RABBITMQ_TEST_URL=$(RABBITMQ_TEST_URL) go test -race -cover -count=1 ./pkg/rabbitmq/...


.PHONY: psql
# mở psql bên trong container postgres
psql:
	docker compose exec postgres sh -c 'psql -U "$$POSTGRES_USER" -d "$$POSTGRES_DB"'

.PHONY: compose-up compose-down docker-build-product docker-compose-logs
compose-up:
	docker compose up -d

compose-down:
	docker compose down --remove-orphans

docker-build-product:
	docker compose build product

docker-compose-logs:
	docker compose logs -f product

.PHONY: clean
clean:
	rm -rf bin

.PHONY: proto-fmt proto-lint proto-gen proto-breaking
proto-fmt:
	buf format -w

proto-lint:
	buf lint

proto-gen:
	buf generate

proto-breaking:
	buf breaking --against '.git#branch=main'


COVERAGE_FOLDER ?= coverage
COVERAGE_EXCLUDE ?= /gen/
COVERAGE_THRESHOLD ?= 50

.PHONY: clean-coverage cover cover-integration
clean-coverage:
	rm -rf $(COVERAGE_FOLDER)	

# chạy test, xuất báo cáo HTML, mở trình duyệt, rồi kiểm tra ngưỡng
cover: clean-coverage
	mkdir -p $(COVERAGE_FOLDER)
	go test -race -count=1 -covermode=atomic -coverpkg=./... -coverprofile=$(COVERAGE_FOLDER)/coverage.tmp ./...
	grep -v -E "$(COVERAGE_EXCLUDE)" $(COVERAGE_FOLDER)/coverage.tmp > $(COVERAGE_FOLDER)/coverage.out
	go tool cover -html=$(COVERAGE_FOLDER)/coverage.out -o $(COVERAGE_FOLDER)/coverage.html
	open $(COVERAGE_FOLDER)/coverage.html
	@total=$$(go tool cover -func=$(COVERAGE_FOLDER)/coverage.out | grep total: | awk '{print $$3}' | sed 's/%//'); \
	if [ $$(echo "$$total < $(COVERAGE_THRESHOLD)" | bc -l) -eq 1 ]; then \
		echo "❌ Coverage ($$total%) is below threshold ($(COVERAGE_THRESHOLD)%)"; \
		exit 1; \
	else \
		echo "✅ Coverage ($$total%) meets threshold ($(COVERAGE_THRESHOLD)%)"; \
	fi

# giống cover nhưng chạy cả integration test, cần RabbitMQ và Postgres đang chạy
cover-integration:
	RABBITMQ_TEST_URL=$(RABBITMQ_TEST_URL) POSTGRES_TEST_URL='$(POSTGRES_TEST_URL)' $(MAKE) cover
