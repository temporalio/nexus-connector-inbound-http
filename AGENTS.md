# Agent instructions

## Run the CI checks before committing

`.github/workflows/ci.yml` is the source of truth. Run every check it runs, in
this order, and fix what fails instead of committing around it:

```bash
.github/scripts/client-version.sh                # ClientVersion must be valid semver
golangci-lint run ./...                          # pinned to v2.13.2 in CI
test -z "$(gofmt -l .)"                          # formatting; `gofmt -w .` to fix
go vet ./...
go run ./internal/cmd/openapi && git diff --exit-code -- openapi.yaml  # needs network
go test -race ./...
go test -tags=integration -run TestIntegration ./...
```

The integration tests need no running `temporal` server: they start their own
development server through the Go SDK test suite, downloading the pinned
Temporal CLI into the user temp directory on first use.

When `ci.yml` changes, update this list to match.

## Contributing and releasing

Read `CONTRIBUTING.md` for the contribution and release process before doing
either. Never push a `v*` tag or publish a draft release by hand; the **Prepare
release** and **Publish release** workflows create the tag and the release. The
version comes from `ClientVersion` in the Go source.
