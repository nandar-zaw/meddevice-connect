FROM golang:1.25.11-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY *.go schema.sql ./
COPY gen/ gen/
COPY web/ web/
RUN CGO_ENABLED=0 go build -trimpath -o /meddevice .

FROM alpine:3.23
COPY --from=build /meddevice /usr/local/bin/meddevice
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/meddevice"]
