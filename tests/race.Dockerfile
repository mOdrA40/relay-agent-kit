FROM golang:1.27.5-bookworm@sha256:d4287285014a0f2664e06158c254c19ac707abbdc2120e66cf6a5b6b6d29ed8f AS deps
WORKDIR /src
ENV GOTOOLCHAIN=local
COPY go.mod go.sum ./
RUN go mod download && go mod verify

FROM deps AS race
RUN --network=none --mount=type=bind,target=/src \
    --mount=type=tmpfs,target=/tmp \
    GOCACHE=/tmp/cache go test -mod=readonly -race -count=1 ./...
