#!/bin/bash
# certs/generate.sh — create a self-signed CA + server + client certs for dev.
# Safe to run from anywhere: always writes into the directory holding this script.

set -euo pipefail
cd "$(dirname "$0")"

rm -f ./*.crt ./*.key ./*.csr ./*.srl

# 1. Generate CA key and cert
openssl genrsa -out ca.key 4096
openssl req -new -x509 -days 365 -key ca.key -out ca.crt \
    -subj "/CN=grpc-dev-ca/O=Dev"

# 2. Inventory Service server cert (signed by CA)
#    SANs cover both the docker service name and localhost (host-run clients).
openssl genrsa -out inventory-server.key 4096
openssl req -new -key inventory-server.key -out inventory-server.csr \
    -subj "/CN=inventory-service/O=Dev"
openssl x509 -req -days 365 \
    -in inventory-server.csr -CA ca.crt -CAkey ca.key -CAcreateserial \
    -out inventory-server.crt \
    -extfile <(printf "subjectAltName=DNS:localhost,DNS:inventory-service,IP:127.0.0.1")

# 3. Order Service client cert — used when order-service calls inventory-service
openssl genrsa -out order-client.key 4096
openssl req -new -key order-client.key -out order-client.csr \
    -subj "/CN=order-service/O=Dev"
openssl x509 -req -days 365 \
    -in order-client.csr -CA ca.crt -CAkey ca.key -CAcreateserial \
    -out order-client.crt

# 4. Test client cert — used by cmd/client when it calls inventory-service directly
openssl genrsa -out test-client.key 4096
openssl req -new -key test-client.key -out test-client.csr \
    -subj "/CN=test-client/O=Dev"
openssl x509 -req -days 365 \
    -in test-client.csr -CA ca.crt -CAkey ca.key -CAcreateserial \
    -out test-client.crt

# 5. Order Service server cert (reserved for when order-service enables TLS)
openssl genrsa -out order-server.key 4096
openssl req -new -key order-server.key -out order-server.csr \
    -subj "/CN=order-service/O=Dev"
openssl x509 -req -days 365 \
    -in order-server.csr -CA ca.crt -CAkey ca.key -CAcreateserial \
    -out order-server.crt \
    -extfile <(printf "subjectAltName=DNS:localhost,DNS:order-service,IP:127.0.0.1")

echo "Certificates generated in $(pwd)"
ls -1 *.crt *.key
