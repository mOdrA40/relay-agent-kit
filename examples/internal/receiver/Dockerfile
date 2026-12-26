FROM golang:1.27.5-bookworm@sha256:d4287285014a0f2664e06158c254c19ac707abbdc2120e66cf6a5b6b6d29ed8f AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download && go mod verify
COPY examples/internal/receiver/main.go .
RUN CGO_ENABLED=0 GOTOOLCHAIN=local go build -mod=readonly -trimpath -buildvcs=false -o /receiver main.go

FROM scratch
COPY --from=build /receiver /receiver
USER 65532:65532
ENTRYPOINT ["/receiver"]
