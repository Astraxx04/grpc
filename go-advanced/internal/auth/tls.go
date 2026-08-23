// internal/auth/tls.go
package auth

import (
    "crypto/tls"
    "crypto/x509"
    "fmt"
    "os"

    "google.golang.org/grpc/credentials"
)

// LoadServerTLS creates TLS credentials for a gRPC server that requires client certificates.
// - certFile: server's certificate (PEM)
// - keyFile: server's private key (PEM)
// - caFile: CA certificate to verify client certs (PEM)
func LoadServerTLS(certFile, keyFile, caFile string) (credentials.TransportCredentials, error) {
    // Load server's certificate and private key
    cert, err := tls.LoadX509KeyPair(certFile, keyFile)
    if err != nil {
        return nil, fmt.Errorf("load server cert: %w", err)
    }

    // Load the CA certificate that signed the client certs
    caCert, err := os.ReadFile(caFile)
    if err != nil {
        return nil, fmt.Errorf("read CA cert: %w", err)
    }
    caPool := x509.NewCertPool()
    if !caPool.AppendCertsFromPEM(caCert) {
        return nil, fmt.Errorf("failed to add CA cert to pool")
    }

    tlsConfig := &tls.Config{
        Certificates: []tls.Certificate{cert},
        ClientAuth:   tls.RequireAndVerifyClientCert, // <-- THIS is the mTLS part
        ClientCAs:    caPool,
        MinVersion:   tls.VersionTLS13,
    }

    return credentials.NewTLS(tlsConfig), nil
}

// LoadClientTLS creates TLS credentials for a gRPC client that presents a certificate.
// - certFile: client's certificate (PEM)
// - keyFile: client's private key (PEM)
// - caFile: CA certificate to verify the server's cert (PEM)
// - serverName: must match the server cert's CN or SAN
func LoadClientTLS(certFile, keyFile, caFile, serverName string) (credentials.TransportCredentials, error) {
    cert, err := tls.LoadX509KeyPair(certFile, keyFile)
    if err != nil {
        return nil, fmt.Errorf("load client cert: %w", err)
    }

    caCert, err := os.ReadFile(caFile)
    if err != nil {
        return nil, fmt.Errorf("read CA cert: %w", err)
    }
    caPool := x509.NewCertPool()
    if !caPool.AppendCertsFromPEM(caCert) {
        return nil, fmt.Errorf("failed to add CA cert to pool")
    }

    tlsConfig := &tls.Config{
        Certificates: []tls.Certificate{cert}, // present our cert to the server
        RootCAs:      caPool,                  // verify the server's cert with this CA
        ServerName:   serverName,
        MinVersion:   tls.VersionTLS13,
    }

    return credentials.NewTLS(tlsConfig), nil
}