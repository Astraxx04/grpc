// cmd/token prints a signed JWT for manual testing against the Order Service.
//
//	go run ./cmd/token                      # 1h token for "customer-alice"
//	go run ./cmd/token bob 24h              # custom subject and lifetime
//	go run ./cmd/token bob -1h              # already-expired token
package main

import (
	"fmt"
	"os"
	"time"

	"github.com/Astraxx04/grpc/go-advanced/internal/auth"
)

func main() {
	subject := "customer-alice"
	if len(os.Args) > 1 {
		subject = os.Args[1]
	}

	duration := 1 * time.Hour
	if len(os.Args) > 2 {
		d, err := time.ParseDuration(os.Args[2])
		if err != nil {
			fmt.Fprintf(os.Stderr, "invalid duration %q: %v\n", os.Args[2], err)
			os.Exit(1)
		}
		duration = d
	}

	secret := os.Getenv("JWT_SECRET")
	if secret == "" {
		secret = "dev-secret-change-in-production"
	}

	// Issuer must match what the Order Service validates against.
	token, err := auth.GenerateToken(secret, "grpc-demo", subject, duration)
	if err != nil {
		fmt.Fprintf(os.Stderr, "generate token: %v\n", err)
		os.Exit(1)
	}

	fmt.Println(token)
}
