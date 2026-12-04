package db

import (
	"fmt"
	"log"
	"os"
	"strconv"
	"time"
)

// Retention: how many days each kind of history is kept (0 = keep forever).
// Devices, their tokens and their latest system info are never purged.
type Retention struct {
	TelemetryDays int // hourly samples (charts, network and IP history)
	HistoryDays   int // commands, device events, notifications and SMS
}

func envDays(name string, def int) int {
	if v := os.Getenv(name); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			return n
		}
		log.Printf("retention: ignoring invalid %s=%q", name, v)
	}
	return def
}

// RetentionFromEnv reads OMNI_RETENTION_TELEMETRY_DAYS (default 90) and
// OMNI_RETENTION_HISTORY_DAYS (default 180).
func RetentionFromEnv() Retention {
	return Retention{
		TelemetryDays: envDays("OMNI_RETENTION_TELEMETRY_DAYS", 90),
		HistoryDays:   envDays("OMNI_RETENTION_HISTORY_DAYS", 180),
	}
}

// Purge deletes rows older than the retention and returns how many per table.
func (d *DB) Purge(r Retention) (map[string]int64, error) {
	type target struct {
		table, column string
		days          int
	}
	targets := []target{
		{"telemetry_metrics", "recorded_at", r.TelemetryDays},
		{"commands", "created_at", r.HistoryDays},
		{"device_events", "created_at", r.HistoryDays},
		{"notifications", "received_at", r.HistoryDays},
		{"sms_messages", "received_at", r.HistoryDays},
	}
	deleted := map[string]int64{}
	for _, t := range targets {
		if t.days <= 0 {
			continue
		}
		// Table and column names are constants above, never user input.
		q := fmt.Sprintf(`DELETE FROM %s WHERE %s < NOW() - make_interval(days => $1)`, t.table, t.column)
		res, err := d.conn.Exec(q, t.days)
		if err != nil {
			return deleted, fmt.Errorf("purge %s: %w", t.table, err)
		}
		if n, _ := res.RowsAffected(); n > 0 {
			deleted[t.table] = n
		}
	}
	return deleted, nil
}

// RunRetention purges once at start-up and then every 24 h, in the background.
func (d *DB) RunRetention(r Retention) {
	if r.TelemetryDays == 0 && r.HistoryDays == 0 {
		log.Println("retention: disabled (history kept forever)")
		return
	}
	log.Printf("retention: telemetry %d days, history %d days (0 = forever), purged daily", r.TelemetryDays, r.HistoryDays)
	go func() {
		for {
			if deleted, err := d.Purge(r); err != nil {
				log.Printf("retention: %v", err)
			} else if len(deleted) > 0 {
				log.Printf("retention: purged %v", deleted)
			}
			time.Sleep(24 * time.Hour)
		}
	}()
}
