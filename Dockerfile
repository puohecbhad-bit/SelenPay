FROM golang:1.27.5-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go build -trimpath -ldflags="-s -w" -o /gateway .

FROM debian:bookworm-slim
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /gateway /usr/local/bin/gateway
COPY LICENSE /usr/share/doc/selenpay/LICENSE
COPY licenses/ /usr/share/doc/selenpay/licenses/
RUN mkdir /data && chown 65532:65532 /data
WORKDIR /data
USER 65532:65532
ENV LISTEN_ADDR=:8080
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/gateway"]
