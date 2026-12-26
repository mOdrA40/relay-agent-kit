FROM golang:1.27.5-bookworm@sha256:d4287285014a0f2664e06158c254c19ac707abbdc2120e66cf6a5b6b6d29ed8f AS base
WORKDIR /src
ENV GOTOOLCHAIN=local

FROM base AS tools
RUN curl -fsSL --retry 3 https://github.com/sqlc-dev/sqlc/releases/download/v1.31.1/sqlc_1.31.1_linux_amd64.tar.gz -o /tmp/sqlc.tgz \
 && echo '497ae4fcdfa64c5b0c311ffe4c2bd991e43991e82e5367792ed78bc2dca27354  /tmp/sqlc.tgz' | sha256sum -c - \
 && tar -xzf /tmp/sqlc.tgz -C /usr/local/bin sqlc
RUN curl -fsSL --retry 3 https://github.com/golangci/golangci-lint/releases/download/v2.16.0/golangci-lint-2.16.0-linux-amd64.tar.gz -o /tmp/lint.tgz \
 && echo '9bb2f6f4a1d527a30f4dbf185efcb6435e86578f3bef62eb0a476467ca15e758  /tmp/lint.tgz' | sha256sum -c - \
 && tar -xzf /tmp/lint.tgz -C /usr/local/bin --strip-components=1 golangci-lint-2.16.0-linux-amd64/golangci-lint
RUN go install golang.org/x/vuln/cmd/govulncheck@v1.11.0

FROM base AS build
COPY go.mod go.sum ./
RUN go mod download && go mod verify
COPY . .
RUN CGO_ENABLED=0 go build -mod=readonly -trimpath -buildvcs=false -o /out/ ./cmd/...

FROM build AS integration-build
RUN CGO_ENABLED=0 go build -mod=readonly -tags=integration -trimpath -buildvcs=false -o /fixture/relay-worker ./cmd/relay-worker

FROM scratch AS integration-worker
COPY --from=integration-build /fixture/relay-worker /bin/relay-worker
USER 65532:65532
ENTRYPOINT ["/bin/relay-worker"]

FROM build AS staging-build
RUN CGO_ENABLED=1 go test -race -c -tags=integration,staging -trimpath -buildvcs=false -o /fixture/staging.test ./internal/webhook

FROM scratch AS staging-tests
COPY --from=staging-build /fixture/staging.test /staging.test
USER 65532:65532
ENTRYPOINT ["/staging.test"]

FROM build AS internal-build
RUN CGO_ENABLED=0 go build -mod=readonly -tags=internaldelivery -trimpath -buildvcs=false -o /private/ ./cmd/... ./internal/cmd/apply ./internal/cmd/journal ./internal/cmd/journalkey

FROM scratch AS internal-runtime
COPY --from=internal-build /private/ /bin/
USER 65532:65532
CMD ["/bin/relay-api"]

FROM scratch
COPY --from=build /out/ /bin/
COPY --from=base /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
USER 65532:65532
CMD ["/bin/relay-api"]
