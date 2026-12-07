# ---- build ----
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /out/argusmon ./cmd/argusmon

# ---- run ----
FROM alpine:3.21
RUN apk add --no-cache ca-certificates
COPY --from=build /out/argusmon /usr/local/bin/argusmon
EXPOSE 8080
ENTRYPOINT ["argusmon"]
