// internal/interceptor/auth.go
package interceptor

import (
    "context"
    "strings"

    "google.golang.org/grpc"
    "google.golang.org/grpc/codes"
    "google.golang.org/grpc/metadata"
    "google.golang.org/grpc/status"

    "github.com/Astraxx04/grpc/go-advanced/internal/auth"
)

// contextKey is unexported to prevent collisions with other packages
type contextKey string

const CustomerIDKey contextKey = "customer_id"

// publicMethods lists RPCs that don't require authentication
var publicMethods = map[string]bool{
    "/grpc.health.v1.Health/Check": true,
    "/grpc.health.v1.Health/Watch": true,
}

// UnaryServerAuth validates JWT tokens from metadata for external-facing services.
func UnaryServerAuth(jwtValidator *auth.JWTValidator) grpc.UnaryServerInterceptor {
    return func(
        ctx context.Context,
        req any,
        info *grpc.UnaryServerInfo,
        handler grpc.UnaryHandler,
    ) (any, error) {
        // Skip auth for health checks and reflection
        if publicMethods[info.FullMethod] {
            return handler(ctx, req)
        }

        // Extract the "authorization" metadata
        md, ok := metadata.FromIncomingContext(ctx)
        if !ok {
            return nil, status.Error(codes.Unauthenticated, "missing metadata")
        }

        authValues := md.Get("authorization")
        if len(authValues) == 0 {
            return nil, status.Error(codes.Unauthenticated, "missing authorization header")
        }

        // Expect "Bearer <token>"
        token := strings.TrimPrefix(authValues[0], "Bearer ")
        if token == authValues[0] {
            return nil, status.Error(codes.Unauthenticated, "invalid authorization format")
        }

        // Validate the JWT and extract claims
        claims, err := jwtValidator.Validate(token)
        if err != nil {
            return nil, status.Errorf(codes.Unauthenticated, "invalid token: %v", err)
        }

        // Inject the customer ID into the context so the RPC handler can use it
        // without re-parsing the token
        ctx = context.WithValue(ctx, CustomerIDKey, claims.Subject)

        return handler(ctx, req)
    }
}