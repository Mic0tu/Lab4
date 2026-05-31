package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
)

type contextKey string

const SubjectKey contextKey = "subject"

var (
	ErrMissingToken = errors.New("missing authorization token")
	ErrInvalidToken = errors.New("invalid token")
	ErrInvalidSub   = errors.New("invalid subject uuid")
)

type claims struct {
	Sub string `json:"sub"`
	Exp int64  `json:"exp"`
}

// Middleware проверяет JWT и кладёт sub (UUID) в контекст.
func Middleware(next http.Handler) http.Handler {
	secret := []byte(env("JWT_SECRET", "dev-secret-change-me"))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sub, err := parseBearer(r.Header.Get("Authorization"), secret)
		if err != nil {
			writeUnauthorized(w, err)
			return
		}
		ctx := context.WithValue(r.Context(), SubjectKey, sub)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func SubjectFromContext(ctx context.Context) (uuid.UUID, bool) {
	v, ok := ctx.Value(SubjectKey).(uuid.UUID)
	return v, ok
}

func parseBearer(header string, secret []byte) (uuid.UUID, error) {
	if header == "" {
		return uuid.Nil, ErrMissingToken
	}
	parts := strings.SplitN(header, " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return uuid.Nil, ErrInvalidToken
	}
	return ParseToken(parts[1], secret)
}

func ParseToken(token string, secret []byte) (uuid.UUID, error) {
	segments := strings.Split(token, ".")
	if len(segments) != 3 {
		return uuid.Nil, ErrInvalidToken
	}

	signingInput := segments[0] + "." + segments[1]
	sig, err := base64.RawURLEncoding.DecodeString(segments[2])
	if err != nil {
		return uuid.Nil, ErrInvalidToken
	}
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write([]byte(signingInput))
	if !hmac.Equal(sig, mac.Sum(nil)) {
		return uuid.Nil, ErrInvalidToken
	}

	payload, err := base64.RawURLEncoding.DecodeString(segments[1])
	if err != nil {
		return uuid.Nil, ErrInvalidToken
	}
	var c claims
	if err := json.Unmarshal(payload, &c); err != nil {
		return uuid.Nil, ErrInvalidToken
	}
	if c.Exp > 0 && time.Now().Unix() > c.Exp {
		return uuid.Nil, ErrInvalidToken
	}
	if c.Sub == "" {
		return uuid.Nil, ErrInvalidSub
	}
	id, err := uuid.Parse(c.Sub)
	if err != nil {
		return uuid.Nil, ErrInvalidSub
	}
	return id, nil
}

// CreateToken выдаёт JWT для тестов (sub = UUID пользователя/профиля).
func CreateToken(sub uuid.UUID, ttl time.Duration) (string, error) {
	secret := []byte(env("JWT_SECRET", "dev-secret-change-me"))
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
	payload, err := json.Marshal(claims{
		Sub: sub.String(),
		Exp: time.Now().Add(ttl).Unix(),
	})
	if err != nil {
		return "", err
	}
	payloadEnc := base64.RawURLEncoding.EncodeToString(payload)
	signingInput := header + "." + payloadEnc
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write([]byte(signingInput))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return signingInput + "." + sig, nil
}

func writeUnauthorized(w http.ResponseWriter, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnauthorized)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
