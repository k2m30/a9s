---
paths:
  - "go.mod"
  - "Makefile"
  - ".golangci.yml"
---

# Toolchain prerequisites

- Go 1.26+ (`brew install go`)
- golangci-lint v2.11+ (`brew install golangci-lint`)
- govulncheck (`go install golang.org/x/vuln/cmd/govulncheck@latest`)
- markdownlint-cli2 (`brew install markdownlint-cli2`) — for markdown linting
