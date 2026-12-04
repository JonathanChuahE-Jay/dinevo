FROM golang:1.26 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /out/server ./cmd/server
FROM gcr.io/distroless/static-debian12
COPY --from=build /out/server /server
ENV APP_ENV=production ADDR=:8080
EXPOSE 8080
USER 65532:65532
ENTRYPOINT ["/server"]
