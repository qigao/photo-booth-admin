FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/picimpact-backend ./cmd/server
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/seed-demo ./cmd/seed-demo

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/picimpact-backend /picimpact-backend
COPY --from=build /out/seed-demo /seed-demo
EXPOSE 8081
USER nonroot:nonroot
ENTRYPOINT ["/picimpact-backend"]
