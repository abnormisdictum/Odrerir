# Build: a static Go binary with the web interface embedded.
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download && go mod verify
COPY cmd ./cmd
COPY internal ./internal
COPY web ./web
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/odrerir ./cmd/odrerir

# Run: distroless has no shell, package manager or other tools to abuse.
FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /out/odrerir /odrerir
USER nonroot:nonroot
EXPOSE 8443
ENTRYPOINT ["/odrerir"]
CMD ["serve"]
