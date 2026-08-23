package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"path/filepath"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	invpb "github.com/Astraxx04/grpc/go-advanced/gen/inventory"
	ordpb "github.com/Astraxx04/grpc/go-advanced/gen/order"
	"github.com/Astraxx04/grpc/go-advanced/internal/auth"
)

const jwtIssuer = "grpc-demo"

// env returns the value of key, or def when unset/empty.
func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func main() {
	fmt.Println("╔══════════════════════════════════════════════════════════════╗")
	fmt.Println("║           gRPC Advanced Patterns — Test Client              ║")
	fmt.Println("╚══════════════════════════════════════════════════════════════╝")

	// The JWT secret must match the one the Order Service was started with.
	jwtSecret := env("JWT_SECRET", "dev-secret-change-in-production")
	certDir := env("CERT_DIR", "certs")
	invAddr := env("INVENTORY_ADDR", "localhost:50052")
	ordAddr := env("ORDER_ADDR", "localhost:50051")

	// ---- Connect to both services ----
	// Inventory Service requires mTLS, so we present our own client certificate.
	invTLS, err := auth.LoadClientTLS(
		filepath.Join(certDir, "test-client.crt"),
		filepath.Join(certDir, "test-client.key"),
		filepath.Join(certDir, "ca.crt"),
		env("INVENTORY_SERVER_NAME", "inventory-service"), // must match server cert SAN
	)
	if err != nil {
		fmt.Printf("FATAL: load client TLS: %v\n", err)
		os.Exit(1)
	}

	invConn, err := grpc.NewClient(invAddr,
		grpc.WithTransportCredentials(invTLS),
	)
	if err != nil {
		fmt.Printf("FATAL: connect to inventory: %v\n", err)
		os.Exit(1)
	}
	defer invConn.Close()

	// Order Service is plaintext + JWT (no mTLS).
	ordConn, err := grpc.NewClient(ordAddr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		fmt.Printf("FATAL: connect to order service: %v\n", err)
		os.Exit(1)
	}
	defer ordConn.Close()

	invClient := invpb.NewInventoryServiceClient(invConn)
	ordClient := ordpb.NewOrderServiceClient(ordConn)

	// ═══════════════════════════════════════════════════════════════
	// TEST 1: Direct Inventory Service call (no auth needed)
	// ═══════════════════════════════════════════════════════════════
	fmt.Println("\n── TEST 1: List products from Inventory Service (direct) ──")
	ctx := context.Background()

	resp, err := invClient.ListProducts(ctx, &invpb.ListProductsRequest{})
	if err != nil {
		fmt.Printf("   ERROR: %v\n", err)
	} else {
		for _, p := range resp.Products {
			fmt.Printf("   %-10s │ %-25s │ $%7.2f │ stock: %d\n",
				p.Id, p.Name, p.Price, p.StockQuantity)
		}
	}

	// ═══════════════════════════════════════════════════════════════
	// TEST 2: Rich error — invalid argument with field violations
	// ═══════════════════════════════════════════════════════════════
	fmt.Println("\n── TEST 2: Rich error — GetProduct with empty ID ──")

	_, err = invClient.GetProduct(ctx, &invpb.GetProductRequest{Id: ""})
	if err != nil {
		st, _ := status.FromError(err)
		fmt.Printf("   Code:    %s\n", st.Code())
		fmt.Printf("   Message: %s\n", st.Message())

		// Extract the structured error details
		for _, detail := range st.Details() {
			switch d := detail.(type) {
			case *errdetails.BadRequest:
				for _, v := range d.FieldViolations {
					fmt.Printf("   Detail:  field %q → %s\n", v.Field, v.Description)
				}
			}
		}
	}

	// ═══════════════════════════════════════════════════════════════
	// TEST 3: Rich error — insufficient stock (precondition failure)
	// ═══════════════════════════════════════════════════════════════
	fmt.Println("\n── TEST 3: Rich error — Update stock beyond available ──")
	fmt.Println("   (Webcam 4K has 30 in stock, requesting -100)")

	_, err = invClient.UpdateStock(ctx, &invpb.UpdateStockRequest{
		ProductId:      "prod-005",
		QuantityChange: -100,
		Reason:         "test",
	})
	if err != nil {
		st, _ := status.FromError(err)
		fmt.Printf("   Code:    %s\n", st.Code())
		fmt.Printf("   Message: %s\n", st.Message())

		for _, detail := range st.Details() {
			switch d := detail.(type) {
			case *errdetails.PreconditionFailure:
				for _, v := range d.Violations {
					fmt.Printf("   Detail:  [%s] %s → %s\n", v.Type, v.Subject, v.Description)
				}
			}
		}
	}

	// ═══════════════════════════════════════════════════════════════
	// TEST 4: Idempotency — same key returns cached result
	// ═══════════════════════════════════════════════════════════════
	fmt.Println("\n── TEST 4: Idempotency — same key, called twice ──")

	for i := 1; i <= 2; i++ {
		resp, err := invClient.UpdateStock(ctx, &invpb.UpdateStockRequest{
			ProductId:      "prod-001",
			QuantityChange: -5,
			Reason:         "idempotency_test",
			IdempotencyKey: "test-key-001",
		})
		if err != nil {
			fmt.Printf("   Call %d ERROR: %v\n", i, err)
		} else {
			fmt.Printf("   Call %d: success=%v, new_quantity=%d\n", i, resp.Success, resp.NewQuantity)
		}
	}
	fmt.Println("   (Both calls return the same result — stock only decremented once)")

	// ═══════════════════════════════════════════════════════════════
	// TEST 5: JWT auth — call Order Service WITHOUT a token
	// ═══════════════════════════════════════════════════════════════
	fmt.Println("\n── TEST 5: Auth — call Order Service without JWT ──")

	_, err = ordClient.CreateOrder(ctx, &ordpb.CreateOrderRequest{
		CustomerId: "cust-001",
		Items:      []*ordpb.OrderItem{{ProductId: "prod-001", Quantity: 1}},
	})
	if err != nil {
		st, _ := status.FromError(err)
		fmt.Printf("   Code:    %s\n", st.Code())
		fmt.Printf("   Message: %s\n", st.Message())
	}

	// ═══════════════════════════════════════════════════════════════
	// TEST 6: JWT auth — call Order Service WITH a valid token
	// ═══════════════════════════════════════════════════════════════
	fmt.Println("\n── TEST 6: Auth — call Order Service with valid JWT ──")

	token, err := auth.GenerateToken(jwtSecret, jwtIssuer, "customer-alice", 1*time.Hour)
	if err != nil {
		fmt.Printf("   ERROR generating token: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("   Generated JWT: %s...%s\n", token[:20], token[len(token)-10:])

	// Attach the token as metadata (gRPC's equivalent of HTTP headers)
	authCtx := metadata.AppendToOutgoingContext(ctx,
		"authorization", "Bearer "+token,
		"x-request-id", "req-12345",
	)

	orderResp, err := ordClient.CreateOrder(authCtx, &ordpb.CreateOrderRequest{
		CustomerId: "customer-alice",
		Items: []*ordpb.OrderItem{
			{ProductId: "prod-002", Quantity: 2},
			{ProductId: "prod-003", Quantity: 1},
		},
	})
	if err != nil {
		fmt.Printf("   ERROR: %v\n", err)
	} else {
		fmt.Printf("   Order created!\n")
		fmt.Printf("   ID:     %s\n", orderResp.Order.Id)
		fmt.Printf("   Status: %s\n", orderResp.Order.Status)
		fmt.Printf("   Total:  $%.2f\n", orderResp.Order.TotalAmount)
		fmt.Printf("   Items:  %d\n", len(orderResp.Order.Items))
		for _, item := range orderResp.Order.Items {
			fmt.Printf("           %s × %d @ $%.2f\n", item.ProductId, item.Quantity, item.UnitPrice)
		}
	}

	// ═══════════════════════════════════════════════════════════════
	// TEST 7: Verify stock was decremented by the cross-service call
	// ═══════════════════════════════════════════════════════════════
	fmt.Println("\n── TEST 7: Verify stock after order ──")

	for _, pid := range []string{"prod-002", "prod-003"} {
		p, err := invClient.GetProduct(ctx, &invpb.GetProductRequest{Id: pid})
		if err != nil {
			fmt.Printf("   %s: ERROR %v\n", pid, err)
		} else {
			fmt.Printf("   %s: %s → stock now: %d\n", pid, p.Name, p.StockQuantity)
		}
	}

	// ═══════════════════════════════════════════════════════════════
	// TEST 8: Cancel order — releases stock back
	// ═══════════════════════════════════════════════════════════════
	if orderResp != nil {
		fmt.Println("\n── TEST 8: Cancel order and verify stock release ──")

		cancelResp, err := ordClient.CancelOrder(authCtx, &ordpb.CancelOrderRequest{
			Id:     orderResp.Order.Id,
			Reason: "changed my mind",
		})
		if err != nil {
			fmt.Printf("   ERROR: %v\n", err)
		} else {
			fmt.Printf("   Cancelled: %v, new status: %s\n", cancelResp.Success, cancelResp.Order.Status)
		}

		fmt.Println("   Stock after cancellation:")
		for _, pid := range []string{"prod-002", "prod-003"} {
			p, _ := invClient.GetProduct(ctx, &invpb.GetProductRequest{Id: pid})
			fmt.Printf("   %s: %s → stock: %d\n", pid, p.Name, p.StockQuantity)
		}
	}

	// ═══════════════════════════════════════════════════════════════
	// TEST 9: Deadline — set a very short timeout
	// ═══════════════════════════════════════════════════════════════
	fmt.Println("\n── TEST 9: Deadline — 1 nanosecond timeout (expect failure) ──")

	deadlineCtx, cancel := context.WithTimeout(authCtx, 1*time.Nanosecond)
	defer cancel()
	time.Sleep(1 * time.Millisecond) // ensure deadline expires

	_, err = ordClient.CreateOrder(deadlineCtx, &ordpb.CreateOrderRequest{
		CustomerId: "customer-alice",
		Items:      []*ordpb.OrderItem{{ProductId: "prod-001", Quantity: 1}},
	})
	if err != nil {
		st, _ := status.FromError(err)
		fmt.Printf("   Code:    %s\n", st.Code())
		fmt.Printf("   Message: %s\n", st.Message())
		if st.Code() == codes.DeadlineExceeded {
			fmt.Println("   ✓ Deadline propagated correctly!")
		}
	}

	// ═══════════════════════════════════════════════════════════════
	// TEST 10: Expired JWT
	// ═══════════════════════════════════════════════════════════════
	fmt.Println("\n── TEST 10: Auth — expired JWT token ──")

	expiredToken, _ := auth.GenerateToken(jwtSecret, jwtIssuer, "customer-bob", -1*time.Hour)
	expiredCtx := metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+expiredToken)

	_, err = ordClient.GetOrder(expiredCtx, &ordpb.GetOrderRequest{Id: "any"})
	if err != nil {
		st, _ := status.FromError(err)
		fmt.Printf("   Code:    %s\n", st.Code())
		fmt.Printf("   Message: %s\n", st.Message())
	}

	fmt.Println("\n╔══════════════════════════════════════════════════════════════╗")
	fmt.Println("║                    All tests complete!                       ║")
	fmt.Println("╚══════════════════════════════════════════════════════════════╝")
}
