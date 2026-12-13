FROM golang:1.27.5 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -o /out/agent-diagnostic ./cmd/agent-diagnostic

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/agent-diagnostic /usr/local/bin/agent-diagnostic
EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/usr/local/bin/agent-diagnostic"]
