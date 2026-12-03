package db

import (
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"github.com/Jeisson005/omni-remote-control/server/internal/models"
)

// ControlState is the remote-control pause: everything, or single devices.
type ControlState struct {
	PausedAll     bool     `json:"paused_all"`
	PausedDevices []string `json:"paused_devices"`
}

// SetPaused pauses or resumes control for "all" or for one device.
func (d *DB) SetPaused(deviceID string, paused bool) error {
	scope := "all"
	if deviceID != "" {
		scope = "device:" + deviceID
	}
	_, err := d.conn.Exec(`INSERT INTO control_state (scope, paused, updated_at) VALUES ($1, $2, NOW())
		ON CONFLICT (scope) DO UPDATE SET paused = EXCLUDED.paused, updated_at = NOW()`, scope, paused)
	return err
}

func (d *DB) GetControlState() (*ControlState, error) {
	rows, err := d.conn.Query(`SELECT scope FROM control_state WHERE paused`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	st := &ControlState{PausedDevices: []string{}}
	for rows.Next() {
		var scope string
		if err := rows.Scan(&scope); err != nil {
			return nil, err
		}
		if scope == "all" {
			st.PausedAll = true
		} else if id, ok := strings.CutPrefix(scope, "device:"); ok {
			st.PausedDevices = append(st.PausedDevices, id)
		}
	}
	return st, rows.Err()
}

// IsPaused tells whether control of deviceID is paused (globally or for it).
// On a database error it answers true: fail closed.
func (d *DB) IsPaused(deviceID string) bool {
	var n int
	err := d.conn.QueryRow(`SELECT COUNT(*) FROM control_state WHERE paused AND (scope = 'all' OR scope = $1)`,
		"device:"+deviceID).Scan(&n)
	return err != nil || n > 0
}

// ListCommands returns the audit trail, newest first. Outputs are cut to
// outputPreview characters (0 = none); before pages back in time.
func (d *DB) ListCommands(deviceID string, limit int, before time.Time, outputPreview int) ([]models.Command, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	if before.IsZero() {
		before = time.Now().Add(time.Minute)
	}
	q := `SELECT id, device_id, type, payload, status, exit_code,
	             LEFT(output, $3), LEFT(error, $3), actor, created_at, completed_at
	      FROM commands WHERE created_at < $1 AND ($2 = '' OR device_id = $2)
	      ORDER BY created_at DESC LIMIT $4`
	rows, err := d.conn.Query(q, before, deviceID, outputPreview, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.Command{}
	for rows.Next() {
		var c models.Command
		var payload []byte
		var completed sql.NullTime
		var output, errText sql.NullString
		if err := rows.Scan(&c.ID, &c.DeviceID, &c.Type, &payload, &c.Status, &c.ExitCode,
			&output, &errText, &c.Actor, &c.CreatedAt, &completed); err != nil {
			return nil, err
		}
		c.Output, c.Error = output.String, errText.String
		_ = json.Unmarshal(payload, &c.Payload)
		if completed.Valid {
			c.CompletedAt = &completed.Time
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
