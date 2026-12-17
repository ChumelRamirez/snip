# syntax=docker/dockerfile:1
FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# The SQLite driver is pure Go, so CGO can stay off and the binary is fully static.
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/snip ./cmd/snip \
 && mkdir /out/data

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/snip /snip
COPY --from=build --chown=65532:65532 /out/data /data
ENV DB_PATH=/data/snip.db
VOLUME /data
EXPOSE 8080
USER 65532:65532
ENTRYPOINT ["/snip"]
