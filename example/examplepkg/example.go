// Package examplepkg provides example functions for testing goautotest.
package examplepkg

import (
	"context"
	"fmt"
	"net/mail"
	"strings"
	"unicode/utf8"
)

// Email represents a parsed email address.
type Email struct {
	Local  string `json:"local"`
	Domain string `json:"domain"`
}

// ParseEmail parses a raw email string into its local and domain parts.
// Returns an error if the email is invalid.
func ParseEmail(raw string) (*Email, error) {
	addr, err := mail.ParseAddress(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid email %q: %w", raw, err)
	}

	parts := strings.SplitN(addr.Address, "@", 2)
	if len(parts) != 2 {
		return nil, fmt.Errorf("invalid email %q: missing @", raw)
	}

	return &Email{Local: parts[0], Domain: parts[1]}, nil
}

// TruncateUTF8 truncates a string to at most maxRunes runes, appending
// a suffix if truncation occurred. It never breaks a multi-byte rune.
func TruncateUTF8(s string, maxRunes int, suffix string) string {
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxRunes]) + suffix
}

// UserRequest is an example struct parameter.
type UserRequest struct {
	Name  string `json:"name"`
	Email string `json:"email"`
	Age   int    `json:"age"`
}

// UserResponse is an example struct return value.
type UserResponse struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	IsValid bool   `json:"is_valid"`
}

// ValidateUser checks a user request and returns a response.
func ValidateUser(ctx context.Context, req UserRequest) (*UserResponse, error) {
	if req.Name == "" {
		return nil, fmt.Errorf("name is required")
	}
	if req.Age < 0 || req.Age > 150 {
		return nil, fmt.Errorf("invalid age: %d", req.Age)
	}
	if req.Email == "" {
		return nil, fmt.Errorf("email is required")
	}

	return &UserResponse{
		ID:      fmt.Sprintf("user_%s_%d", strings.ToLower(req.Name), req.Age),
		Name:    req.Name,
		IsValid: true,
	}, nil
}

// Divide performs integer division, returning an error on division by zero.
func Divide(a, b int) (int, int, error) {
	if b == 0 {
		return 0, 0, fmt.Errorf("division by zero")
	}
	return a / b, a % b, nil
}
