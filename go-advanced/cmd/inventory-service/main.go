// cmd/inventory-service/main.go
package main

import (
	"context"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"os/signal"
	"syscall"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/reflection"

	pb "github.com/Astraxx04/grpc/go-advanced/gen/inventory"
	authpkg "github.com/Astraxx04/grpc/go-advanced/internal/auth"
	"github.com/Astraxx04/grpc/go-advanced/internal/db"
	"github.com/Astraxx04/grpc/go-advanced/internal/interceptor"
	inventorysvc "github.com/Astraxx04/grpc/go-advanced/internal/inventory"
)

// env returns the value of key, or def when unset/empty.
func env(key, def string) string {
    if v := os.Getenv(key); v != "" {
        return v
    }
    return def
}

func main() {
    logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

    // ---- Database ----
    ctx := context.Background()
    pool, err := db.NewPool(ctx, os.Getenv("DATABASE_URL"))
    if err != nil {
        logger.Error("failed to connect to database", "error", err)
        os.Exit(1)
    }
    defer pool.Close()

    // ---- TLS (mTLS for service-to-service) ----
    certDir := env("CERT_DIR", "certs")
    tlsCreds, err := authpkg.LoadServerTLS(
        filepath.Join(certDir, "inventory-server.crt"),
        filepath.Join(certDir, "inventory-server.key"),
        filepath.Join(certDir, "ca.crt"), // verify client certs against this CA
    )
    if err != nil {
        logger.Error("failed to load TLS creds", "error", err)
        os.Exit(1)
    }

    // ---- gRPC Server ----
    server := grpc.NewServer(
        grpc.Creds(tlsCreds),  // enable mTLS
        grpc.ChainUnaryInterceptor(
            interceptor.UnaryServerRecovery(logger),
            interceptor.UnaryServerLogging(logger),
            // No JWT auth here — this service trusts mTLS identity
        ),
        grpc.ChainStreamInterceptor(
            interceptor.StreamServerLogging(logger),
        ),
        // Keepalive settings for long-lived connections
        grpc.KeepaliveParams(keepalive.ServerParameters{
            MaxConnectionIdle: 5 * time.Minute,   // close idle connections after 5m
            Time:              1 * time.Minute,    // ping clients every 1m
            Timeout:           20 * time.Second,   // wait 20s for ping ack
        }),
        grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{
            MinTime:             30 * time.Second,  // minimum interval clients can ping
            PermitWithoutStream: true,              // allow pings even without active RPCs
        }),
    )

    // Register the inventory service
    inventoryServer := inventorysvc.NewServer(pool, logger)
    pb.RegisterInventoryServiceServer(server, inventoryServer)

    // Register health checking
    healthServer := health.NewServer()
    healthpb.RegisterHealthServer(server, healthServer)
    healthServer.SetServingStatus("inventory.InventoryService", healthpb.HealthCheckResponse_SERVING)

    // Register reflection (enables grpcurl discovery)
    reflection.Register(server)

    // ---- Listen ----
    addr := ":" + env("GRPC_PORT", "50052")
    lis, err := net.Listen("tcp", addr)
    if err != nil {
        logger.Error("failed to listen", "error", err)
        os.Exit(1)
    }

    // ---- Graceful Shutdown ----
    go func() {
        sigCh := make(chan os.Signal, 1)
        signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
        sig := <-sigCh
        logger.Info("received signal, shutting down", "signal", sig)

        // GracefulStop waits for in-flight RPCs to complete
        healthServer.SetServingStatus("inventory.InventoryService", healthpb.HealthCheckResponse_NOT_SERVING)
        server.GracefulStop()
    }()

    logger.Info("Inventory Service listening", "addr", addr)
    if err := server.Serve(lis); err != nil {
        logger.Error("server failed", "error", err)
        os.Exit(1)
    }
}