# Reproducible release build: tests, then binaries for every target.
#   scripts/build.sh            (writes dist/)
FROM golang:1.27.4-alpine@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280 AS build
ENV CGO_ENABLED=0 GOTOOLCHAIN=local GOFLAGS=-mod=readonly
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download && go mod verify
COPY . .
RUN cd web/static/vendor && sha256sum -c SHA256SUMS >/dev/null
RUN unformatted=$(gofmt -l .) && [ -z "$unformatted" ] || { echo "not gofmt'ed: $unformatted"; exit 1; }
RUN go vet ./... && go vet -tags integration ./... && go test -count=1 ./...
ARG VERSION=dev
ARG COMMIT=unknown
RUN scripts/release-build.sh "$VERSION" /out "$COMMIT"

FROM scratch AS dist
COPY --from=build /out/ /
