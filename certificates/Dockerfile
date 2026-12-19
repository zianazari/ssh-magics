FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
RUN CGO_ENABLED=0 go build -o /out/ssh-ca ./cmd/ssh-ca \
 && CGO_ENABLED=0 go build -o /out/ssh-cert ./cmd/ssh-cert

# The CA service
FROM alpine:3.21 AS ca
COPY --from=build /out/ssh-ca /usr/local/bin/ssh-ca
VOLUME /data
EXPOSE 8080
CMD ["ssh-ca"]

# A user's machine: ssh client + the ssh-cert CLI
FROM alpine:3.21 AS client
RUN apk add --no-cache openssh-client openssh-keygen
COPY --from=build /out/ssh-cert /usr/local/bin/ssh-cert
CMD ["sleep", "infinity"]
