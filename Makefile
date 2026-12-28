# 本地统一开发/验证入口。
# CI 另外覆盖 Postgres/S3/分享包浏览器门禁；这里的 verify 是提交前的最小完整闭环。

.PHONY: verify verify-go verify-web lint eval-coverage

verify: verify-go verify-web

verify-go:
	GOWORK=off go test ./...

verify-web:
	cd web && npm run build

lint:
	@diff=$$(gofmt -l .); if [ -n "$$diff" ]; then echo "gofmt needed:"; echo "$$diff"; exit 1; fi
	@command -v staticcheck >/dev/null || { echo "staticcheck not found: go install honnef.co/go/tools/cmd/staticcheck@v0.8.1"; exit 1; }
	GOWORK=off go vet ./...
	staticcheck ./...
	cd web && npm run typecheck:strict

eval-coverage:
	GOWORK=off go run ./scripts/ai_eval -coverage
