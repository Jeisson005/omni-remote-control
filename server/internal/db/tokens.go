package db

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// DeviceToken is an enrollment credential for one device. The plaintext token
// is only returned once, by CreateDeviceToken.
type DeviceToken struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	DeviceID   string     `json:"device_id,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
}

// HashToken returns the hex SHA-256 used to look tokens up.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// CreateDeviceToken creates a token for a device to be enrolled and returns it
// with its plaintext value ("odt_" + 48 hex chars).
func (d *DB) CreateDeviceToken(name string) (*DeviceToken, string, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return nil, "", err
	}
	plain := "odt_" + hex.EncodeToString(buf)
	t := &DeviceToken{ID: uuid.New().String(), Name: name, CreatedAt: time.Now()}
	_, err := d.conn.Exec(`INSERT INTO device_tokens (id, name, token_hash, created_at) VALUES ($1, $2, $3, $4)`,
		t.ID, t.Name, HashToken(plain), t.CreatedAt)
	if err != nil {
		return nil, "", err
	}
	return t, plain, nil
}

// GetActiveDeviceToken resolves a plaintext token; nil when unknown or revoked.
func (d *DB) GetActiveDeviceToken(plain string) (*DeviceToken, error) {
	var t DeviceToken
	var deviceID sql.NullString
	var lastUsed sql.NullTime
	err := d.conn.QueryRow(`SELECT id, name, device_id, created_at, last_used_at FROM device_tokens
		WHERE token_hash = $1 AND revoked_at IS NULL`, HashToken(plain)).
		Scan(&t.ID, &t.Name, &deviceID, &t.CreatedAt, &lastUsed)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	t.DeviceID = deviceID.String
	if lastUsed.Valid {
		t.LastUsedAt = &lastUsed.Time
	}
	_, _ = d.conn.Exec(`UPDATE device_tokens SET last_used_at = NOW() WHERE id = $1`, t.ID)
	return &t, nil
}

// BindDeviceToken ties an unbound token to the first device that uses it.
// It is a no-op when the token is already bound to deviceID, and an error when
// it is bound to another device (a token can never move between devices).
func (d *DB) BindDeviceToken(t *DeviceToken, deviceID string) error {
	if deviceID == "" {
		return fmt.Errorf("device_id is required")
	}
	if t.DeviceID == deviceID {
		return nil
	}
	if t.DeviceID != "" {
		return fmt.Errorf("token is bound to another device")
	}
	res, err := d.conn.Exec(`UPDATE device_tokens SET device_id = $1 WHERE id = $2 AND device_id IS NULL`, deviceID, t.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("token is bound to another device")
	}
	t.DeviceID = deviceID
	return nil
}

func (d *DB) ListDeviceTokens() ([]DeviceToken, error) {
	rows, err := d.conn.Query(`SELECT id, name, device_id, created_at, last_used_at, revoked_at
		FROM device_tokens ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DeviceToken{}
	for rows.Next() {
		var t DeviceToken
		var deviceID sql.NullString
		var lastUsed, revoked sql.NullTime
		if err := rows.Scan(&t.ID, &t.Name, &deviceID, &t.CreatedAt, &lastUsed, &revoked); err != nil {
			return nil, err
		}
		t.DeviceID = deviceID.String
		if lastUsed.Valid {
			t.LastUsedAt = &lastUsed.Time
		}
		if revoked.Valid {
			t.RevokedAt = &revoked.Time
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// RevokeDeviceToken revokes a token and returns the device it was bound to.
func (d *DB) RevokeDeviceToken(id string) (string, bool, error) {
	var deviceID sql.NullString
	err := d.conn.QueryRow(`UPDATE device_tokens SET revoked_at = NOW()
		WHERE id = $1 AND revoked_at IS NULL RETURNING device_id`, id).Scan(&deviceID)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return deviceID.String, true, nil
}
