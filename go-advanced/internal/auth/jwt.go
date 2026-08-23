// internal/auth/jwt.go
package auth

import (
    "errors"
    "fmt"
    "time"

    "github.com/golang-jwt/jwt/v5"
)

type JWTValidator struct {
    secretKey []byte
    issuer    string
}

func NewJWTValidator(secretKey, issuer string) *JWTValidator {
    return &JWTValidator{
        secretKey: []byte(secretKey),
        issuer:    issuer,
    }
}

// Validate parses and validates a JWT token, returning the claims.
func (v *JWTValidator) Validate(tokenString string) (*jwt.RegisteredClaims, error) {
    token, err := jwt.ParseWithClaims(tokenString, &jwt.RegisteredClaims{}, func(token *jwt.Token) (any, error) {
        // Verify the signing method
        if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
            return nil, fmt.Errorf("unexpected signing method: %v", token.Header["alg"])
        }
        return v.secretKey, nil
    })
    if err != nil {
        return nil, fmt.Errorf("parse token: %w", err)
    }

    claims, ok := token.Claims.(*jwt.RegisteredClaims)
    if !ok || !token.Valid {
        return nil, errors.New("invalid claims")
    }

    if claims.Issuer != v.issuer {
        return nil, fmt.Errorf("invalid issuer: got %q, want %q", claims.Issuer, v.issuer)
    }

    return claims, nil
}

// GenerateToken creates a signed JWT (for testing / dev use).
func GenerateToken(secretKey, issuer, customerID string, duration time.Duration) (string, error) {
    claims := &jwt.RegisteredClaims{
        Subject:   customerID,
        Issuer:    issuer,
        ExpiresAt: jwt.NewNumericDate(time.Now().Add(duration)),
        IssuedAt:  jwt.NewNumericDate(time.Now()),
    }

    token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
    return token.SignedString([]byte(secretKey))
}