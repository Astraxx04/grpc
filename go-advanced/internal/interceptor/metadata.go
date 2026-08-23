// internal/interceptor/metadata.go
package interceptor

import (
    "context"

    "google.golang.org/grpc"
    "google.golang.org/grpc/metadata"
)

// headersToForward lists metadata keys that should propagate across service boundaries.
var headersToForward = []string{
    "x-request-id",
    "traceparent",      // W3C trace context
    "tracestate",
}

// UnaryClientMetadataForward copies specified metadata from the incoming server
// context to the outgoing client call.
func UnaryClientMetadataForward() grpc.UnaryClientInterceptor {
    return func(
        ctx context.Context,
        method string,
        req, reply any,
        cc *grpc.ClientConn,
        invoker grpc.UnaryInvoker,
        opts ...grpc.CallOption,
    ) error {
        // Check if there's incoming metadata (we're being called as part of a server handler)
        incomingMD, ok := metadata.FromIncomingContext(ctx)
        if ok {
            // Build outgoing metadata from the forwarded headers
            pairs := make([]string, 0)
            for _, key := range headersToForward {
                if vals := incomingMD.Get(key); len(vals) > 0 {
                    pairs = append(pairs, key, vals[0])
                }
            }
            if len(pairs) > 0 {
                outgoingMD := metadata.Pairs(pairs...)
                ctx = metadata.NewOutgoingContext(ctx, outgoingMD)
            }
        }

        return invoker(ctx, method, req, reply, cc, opts...)
    }
}