# Miso

Miso is an S3-backed module and provider registry for Terraform and OpenTofu. The provider network mirror is still in development.

See the [registry guide](docs/registry.md) for setup, publishing, and client configuration. The sample configuration allows public reads and disables writes. Set `APP_SECRET` to restrict reads and a distinct `APP_PUBLISH_SECRET` to enable publishing.

Run `task build` to build the server and CLI. Run `go test -race ./...` and `go vet ./...` to check the code.
