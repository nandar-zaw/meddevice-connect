package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	sessionCookie = "meddevice_session"
	sessionTTL    = 15 * time.Minute
	issuer        = "meddevice-connect"
	audience      = "bench-dashboard"
)

type claims struct {
	Role string `json:"role"`
	jwt.RegisteredClaims
}

func checkPassword(expected, supplied string) bool {
	want := sha256.Sum256([]byte(expected))
	got := sha256.Sum256([]byte(supplied))
	return subtle.ConstantTimeCompare(want[:], got[:]) == 1
}

func signSession(key []byte, role string, now time.Time) (string, error) {
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims{
		Role: role,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject: role, Issuer: issuer, Audience: jwt.ClaimStrings{audience},
			IssuedAt: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(now.Add(sessionTTL)),
		},
	}).SignedString(key)
}

func parseSession(key []byte, raw string) (claims, bool) {
	var identity claims
	token, err := jwt.ParseWithClaims(raw, &identity, func(_ *jwt.Token) (any, error) {
		return key, nil
	}, jwt.WithValidMethods([]string{"HS256"}), jwt.WithIssuer(issuer),
		jwt.WithAudience(audience), jwt.WithExpirationRequired())
	return identity, err == nil && token.Valid && identity.Subject == identity.Role &&
		(identity.Role == "viewer" || identity.Role == "operator")
}

func (a *app) identity(r *http.Request) (claims, bool) {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return claims{}, false
	}
	return parseSession(a.key, cookie.Value)
}

func setSession(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: value, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, MaxAge: maxAge,
	})
}
