// Package auth holds the two credentials of the server:
//
//   - the admin key (OMNI_ADMIN_KEY): REST API and MCP, i.e. whoever controls
//     the devices (people, scripts, AI agents);
//   - device tokens (one per enrolled device, see db.DeviceToken): the
//     WebSocket and the HTTP ingest endpoints a device reports to.
//
// Both travel as "Authorization: Bearer <secret>".
package auth

import (
	"context"
	"crypto/subtle"
	"net/http"
	"strings"

	"github.com/Jeisson005/omni-remote-control/server/internal/db"
)

type ctxKey struct{}

type Auth struct {
	adminKey []byte
	db       *db.DB
}

func New(adminKey string, database *db.DB) *Auth {
	return &Auth{adminKey: []byte(adminKey), db: database}
}

// Bearer extracts the bearer secret from the Authorization header.
func Bearer(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if len(h) > 7 && strings.EqualFold(h[:7], "bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

func (a *Auth) IsAdmin(r *http.Request) bool {
	b := Bearer(r)
	return b != "" && subtle.ConstantTimeCompare([]byte(b), a.adminKey) == 1
}

// Device resolves the request's device token (nil when missing, unknown or revoked).
func (a *Auth) Device(r *http.Request) *db.DeviceToken {
	b := Bearer(r)
	if b == "" || !strings.HasPrefix(b, "odt_") {
		return nil
	}
	t, err := a.db.GetActiveDeviceToken(b)
	if err != nil {
		return nil
	}
	return t
}

// WithDevice stores the authenticated device token in the request context.
func WithDevice(r *http.Request, t *db.DeviceToken) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), ctxKey{}, t))
}

// DeviceFrom returns the device token of a device-authenticated request
// (nil when the request was authenticated with the admin key).
func DeviceFrom(r *http.Request) *db.DeviceToken {
	t, _ := r.Context().Value(ctxKey{}).(*db.DeviceToken)
	return t
}

// Unauthorized writes a 401 JSON error.
func Unauthorized(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("WWW-Authenticate", `Bearer realm="omni"`)
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = w.Write([]byte(`{"error":"unauthorized"}` + "\n"))
}
