# Contributing

Before opening a pull request, run:

```
gofmt -l .
go mod tidy -diff
go vet ./...
go test -race ./...
make e2e
```

`gofmt` must print nothing. `make e2e` needs [Foundry](https://getfoundry.sh); it downloads rwa-platform-evm and the
contract libraries into `.deps`.

A new tool needs a description, schemas for its input and output, and a test that text from the chain or a document stays in
blocks marked `untrusted`. A new action of `prepare_transaction` needs an end-to-end test that executes the batch. Tools that
sign, send transactions or handle keys are not accepted.
