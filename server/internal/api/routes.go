package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Jeisson005/omni-remote-control/server/internal/auth"
	"github.com/Jeisson005/omni-remote-control/server/internal/db"
	"github.com/Jeisson005/omni-remote-control/server/internal/models"
	"github.com/Jeisson005/omni-remote-control/server/internal/ws"
	"github.com/Jeisson005/omni-remote-control/server/web"
	"github.com/google/uuid"
)

// Version of the server (reported over MCP).
const Version = "0.2.0"

type Server struct {
	db   *db.DB
	hub  *ws.Hub
	auth *auth.Auth
}

func NewServer(database *db.DB, hub *ws.Hub, a *auth.Auth) *Server {
	return &Server{db: database, hub: hub, auth: a}
}

func (s *Server) SetupRoutes() http.Handler {
	mux := http.NewServeMux()

	// Devices: WebSocket (token checked by the hub) and HTTP ingest (token checked in authorize).
	mux.HandleFunc("/ws/devices", s.hub.HandleWebSocket)
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "time": time.Now().UTC().Format(time.RFC3339)})
	})
	mux.HandleFunc("/api/v1/telemetry", s.handleTelemetryIngest)
	mux.HandleFunc("/api/v1/notifications", s.handleNotificationIngest)
	mux.HandleFunc("/api/v1/sms", s.handleSmsIngest)

	// Admin (people, scripts, AI agents)
	mux.HandleFunc("/api/v1/devices", s.handleDevices)
	mux.HandleFunc("/api/v1/devices/", s.handleDeviceSubroutes)
	mux.HandleFunc("/api/v1/commands", s.handleCommandList)
	mux.HandleFunc("/api/v1/commands/", s.handleCommands)
	mux.HandleFunc("/api/v1/control", s.handleControl)
	mux.HandleFunc("/api/v1/device-tokens", s.handleDeviceTokens)
	mux.HandleFunc("/api/v1/device-tokens/", s.handleDeviceTokens)
	mux.HandleFunc("/api/v1/mcp/tools", s.handleMCPTools)
	mux.HandleFunc("/api/v1/mcp/tools/call", s.handleMCPToolCall)
	mux.Handle("/mcp", s.mcpHandler())

	// Web panel (static files, embedded). It reaches the data through /api/
	// with the panel key that nginx adds behind the panel password.
	mux.Handle("/", http.FileServerFS(web.FS))

	return s.authorize(mux)
}

// isDeviceRoute tells the endpoints a device reports to (device token or admin key).
func isDeviceRoute(r *http.Request) bool {
	if r.Method != http.MethodPost {
		return false
	}
	switch r.URL.Path {
	case "/api/v1/telemetry", "/api/v1/notifications", "/api/v1/sms":
		return true
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	return len(parts) == 5 && parts[0] == "api" && parts[2] == "devices" &&
		(parts[4] == "telemetry" || parts[4] == "events" || parts[4] == "fcm-token")
}

// isStatic tells requests for the panel's own files (no data in them):
// any GET outside the API, MCP, device socket and health endpoints. Unknown
// paths get the file server's 404.
func isStatic(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	p := r.URL.Path
	return !strings.HasPrefix(p, "/api/") && p != "/mcp" && !strings.HasPrefix(p, "/mcp/") &&
		!strings.HasPrefix(p, "/ws/") && p != "/health"
}

func (s *Server) authorize(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		actor := s.auth.AdminActor(r)
		switch {
		case r.URL.Path == "/health" || r.URL.Path == "/ws/devices" || isStatic(r):
			next.ServeHTTP(w, r)
		case actor != "":
			// The panel's password travels by itself with every browser request
			// (Basic auth), so its writes must prove they come from the panel's
			// own script: a header a cross-site form or image cannot send.
			if actor == auth.ActorPanel && r.Method != http.MethodGet && r.Method != http.MethodHead &&
				r.Header.Get("X-Panel") != "1" {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "missing X-Panel header"})
				return
			}
			if r.URL.Path == "/mcp" {
				actor = auth.ActorMCP
			}
			next.ServeHTTP(w, r.WithContext(auth.WithActor(r.Context(), actor)))
		case isDeviceRoute(r):
			t := s.auth.Device(r)
			if t == nil {
				auth.Unauthorized(w)
				return
			}
			next.ServeHTTP(w, auth.WithDevice(r, t))
		default:
			auth.Unauthorized(w)
		}
	})
}

// deviceFor returns the device a device-authenticated request may write to:
// the token's device, binding the token on first use. Admin requests may
// write to any device (claimed must then be set).
func (s *Server) deviceFor(w http.ResponseWriter, r *http.Request, claimed string) (string, bool) {
	t := auth.DeviceFrom(r)
	if t == nil {
		if claimed == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "device_id is required"})
			return "", false
		}
		return claimed, true
	}
	if claimed == "" {
		claimed = t.DeviceID
	}
	if err := s.db.BindDeviceToken(t, claimed); err != nil {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
		return "", false
	}
	return t.DeviceID, true
}

func (s *Server) handleTelemetryIngest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var metric models.TelemetryMetric
	if err := json.NewDecoder(r.Body).Decode(&metric); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid telemetry payload: " + err.Error()})
		return
	}
	deviceID, ok := s.deviceFor(w, r, metric.DeviceID)
	if !ok {
		return
	}
	metric.DeviceID = deviceID
	if metric.RecordedAt.IsZero() {
		metric.RecordedAt = time.Now()
	}
	if err := s.db.InsertTelemetry(&metric); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to store telemetry: " + err.Error()})
		return
	}
	_ = s.db.UpdateDeviceStatus(metric.DeviceID, "online")
	writeJSON(w, http.StatusCreated, map[string]interface{}{"status": "success"})
}

// handleDeviceTokens: POST {name} creates a token (shown once), GET lists,
// DELETE /api/v1/device-tokens/{id} revokes and disconnects the device.
func (s *Server) handleDeviceTokens(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, "/api/v1/device-tokens"), "/")
	switch {
	case id == "" && r.Method == http.MethodGet:
		tokens, err := s.db.ListDeviceTokens()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, tokens)
	case id == "" && r.Method == http.MethodPost:
		var req struct {
			Name string `json:"name"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if strings.TrimSpace(req.Name) == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "name is required"})
			return
		}
		t, plain, err := s.db.CreateDeviceToken(strings.TrimSpace(req.Name))
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"id": t.ID, "name": t.Name, "token": plain})
	case id != "" && r.Method == http.MethodDelete:
		deviceID, found, err := s.db.RevokeDeviceToken(id)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if !found {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "token not found or already revoked"})
			return
		}
		if deviceID != "" {
			s.hub.Disconnect(deviceID)
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "revoked", "device_id": deviceID})
	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleDevices(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	devices, err := s.db.GetDevices()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	s.annotateDevices(devices)
	writeJSON(w, http.StatusOK, devices)
}

func (s *Server) handleDeviceSubroutes(w http.ResponseWriter, r *http.Request) {
	// Pattern: /api/v1/devices/{id} or /api/v1/devices/{id}/telemetry or /api/v1/devices/{id}/commands
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) < 4 {
		http.Error(w, "Invalid path", http.StatusBadRequest)
		return
	}

	deviceID := parts[3]

	if len(parts) == 4 {
		// /api/v1/devices/{id}
		if r.Method == http.MethodGet {
			dev, err := s.db.GetDevice(deviceID)
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}
			if dev == nil {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "Device not found"})
				return
			}
			if s.hub.IsDeviceOnline(dev.ID) {
				dev.Status = "online"
			}
			writeJSON(w, http.StatusOK, dev)
			return
		}
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	action := parts[4]
	switch action {
	case "telemetry":
		if r.Method == http.MethodGet {
			isLive := r.URL.Query().Get("live") == "true" || r.URL.Query().Get("live") == "1"
			if len(parts) > 5 && parts[5] == "live" {
				isLive = true
			}

			if isLive {
				metric, err := s.liveTelemetry(r.Context(), deviceID)
				if err != nil {
					writeJSON(w, http.StatusBadGateway, map[string]interface{}{"error": "Failed to collect live telemetry: " + err.Error()})
					return
				}
				writeJSON(w, http.StatusOK, metric)
				return
			}

			limitStr := r.URL.Query().Get("limit")
			limit := 20
			if limitStr != "" {
				if l, err := strconv.Atoi(limitStr); err == nil {
					limit = l
				}
			}
			// Charts ask for a time window: ?since=RFC3339
			var since time.Time
			if v := r.URL.Query().Get("since"); v != "" {
				t, err := time.Parse(time.RFC3339, v)
				if err != nil {
					writeJSON(w, http.StatusBadRequest, map[string]string{"error": "since must be RFC3339"})
					return
				}
				since = t
			}

			metrics, err := s.db.GetTelemetrySince(deviceID, since, limit)
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, metrics)
			return
		} else if r.Method == http.MethodPost {
			var metric models.TelemetryMetric
			if err := json.NewDecoder(r.Body).Decode(&metric); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid telemetry payload: " + err.Error()})
				return
			}
			dev, ok := s.deviceFor(w, r, deviceID)
			if !ok {
				return
			}
			deviceID, metric.DeviceID = dev, dev
			if metric.RecordedAt.IsZero() {
				metric.RecordedAt = time.Now()
			}
			if err := s.db.InsertTelemetry(&metric); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to store telemetry: " + err.Error()})
				return
			}
			_ = s.db.UpdateDeviceStatus(deviceID, "online")
			writeJSON(w, http.StatusCreated, map[string]interface{}{"status": "success", "metric": metric})
			return
		}
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)

	case "events":
		if r.Method == http.MethodGet {
			limitStr := r.URL.Query().Get("limit")
			limit := 50
			if limitStr != "" {
				if l, err := strconv.Atoi(limitStr); err == nil {
					limit = l
				}
			}
			eventType := r.URL.Query().Get("type")
			events, err := s.db.GetEvents(deviceID, eventType, limit)
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, events)
			return
		} else if r.Method == http.MethodPost {
			var ev models.DeviceEvent
			if err := json.NewDecoder(r.Body).Decode(&ev); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid event payload: " + err.Error()})
				return
			}
			dev, ok := s.deviceFor(w, r, deviceID)
			if !ok {
				return
			}
			deviceID, ev.DeviceID = dev, dev
			if ev.CreatedAt.IsZero() {
				ev.CreatedAt = time.Now()
			}
			if err := s.db.InsertEvent(&ev); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to store event: " + err.Error()})
				return
			}
			_ = s.db.UpdateDeviceStatus(deviceID, "online")
			writeJSON(w, http.StatusCreated, map[string]interface{}{"status": "success", "event": ev})
			return
		}
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)

	case "commands":
		if r.Method == http.MethodPost {
			var req struct {
				Type       string                 `json:"type"`
				Payload    map[string]interface{} `json:"payload"`
				TimeoutSec int                    `json:"timeout_sec"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid request body"})
				return
			}

			if req.Type == "" {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Command type is required"})
				return
			}

			timeout := 15 * time.Second
			if req.TimeoutSec > 0 {
				timeout = time.Duration(req.TimeoutSec) * time.Second
			}

			cmd := &models.Command{
				ID:        uuid.New().String(),
				Actor:     auth.ActorFrom(r.Context()),
				DeviceID:  deviceID,
				Type:      req.Type,
				Payload:   req.Payload,
				CreatedAt: time.Now(),
			}

			executedCmd, err := s.hub.SendCommand(cmd, timeout)
			if err != nil {
				writeJSON(w, http.StatusBadGateway, map[string]interface{}{
					"error":   err.Error(),
					"command": executedCmd,
				})
				return
			}

			writeJSON(w, http.StatusOK, executedCmd)
			return
		}
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)

	case "screenshot":
		if r.Method != http.MethodGet {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		payload := map[string]any{"max_width": 0}
		for _, k := range []string{"max_width", "x", "y", "width", "height"} {
			if v, err := strconv.Atoi(r.URL.Query().Get(k)); err == nil {
				payload[k] = v
			}
		}
		res, err := s.screenshot(r.Context(), deviceID, payload)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]interface{}{"error": err.Error()})
			return
		}
		w.Header().Set("Content-Type", res.ImageMIME)
		w.Header().Set("Content-Length", strconv.Itoa(len(res.Image)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(res.Image)
		return

	case "notifications":
		// /api/v1/devices/{id}/notifications/action
		if len(parts) > 5 && parts[5] == "action" {
			if r.Method != http.MethodPost {
				http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
				return
			}
			var req struct {
				Key         string `json:"key"`
				ActionIndex int    `json:"action_index"`
				ReplyText   string `json:"reply_text"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid request body"})
				return
			}
			if req.Key == "" {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "notification key is required"})
				return
			}
			output, err := s.executeDeviceCommand(r.Context(), deviceID, "notification_action", map[string]interface{}{
				"key":          req.Key,
				"action_index": req.ActionIndex,
				"reply_text":   req.ReplyText,
			})
			if err != nil {
				writeJSON(w, http.StatusBadGateway, map[string]interface{}{"error": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, map[string]interface{}{"status": "success", "result": output})
			return
		}

		if r.Method != http.MethodGet {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}

		limit := parseLimit(r, 50)
		isLive := r.URL.Query().Get("live") == "true" || r.URL.Query().Get("live") == "1" ||
			(len(parts) > 5 && parts[5] == "live")

		if isLive {
			records, err := s.collectLiveNotifications(r.Context(), deviceID, limit)
			if err != nil {
				writeJSON(w, http.StatusBadGateway, map[string]interface{}{"error": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, records)
			return
		}

		records, err := s.db.GetNotifications(deviceID, limit)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, records)
		return

	case "sms":
		if r.Method == http.MethodPost {
			var req struct {
				Address string `json:"address"`
				Body    string `json:"body"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid request body"})
				return
			}
			if req.Address == "" || req.Body == "" {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "address and body are required"})
				return
			}
			output, err := s.executeDeviceCommand(r.Context(), deviceID, "send_sms", map[string]interface{}{
				"address": req.Address,
				"body":    req.Body,
			})
			if err != nil {
				writeJSON(w, http.StatusBadGateway, map[string]interface{}{"error": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, map[string]interface{}{"status": "success", "result": output})
			return
		}

		if r.Method != http.MethodGet {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}

		limit := parseLimit(r, 50)
		isLive := r.URL.Query().Get("live") == "true" || r.URL.Query().Get("live") == "1" ||
			(len(parts) > 5 && parts[5] == "live")

		if isLive {
			messages, err := s.collectLiveSms(r.Context(), deviceID, limit)
			if err != nil {
				writeJSON(w, http.StatusBadGateway, map[string]interface{}{"error": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, messages)
			return
		}

		messages, err := s.db.GetSmsMessages(deviceID, limit)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, messages)
		return

	case "fcm-token":
		if r.Method != http.MethodPost {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Token string `json:"token"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Token == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "token is required"})
			return
		}
		dev, ok := s.deviceFor(w, r, deviceID)
		if !ok {
			return
		}
		if err := s.db.UpdateDeviceFCMToken(dev, req.Token); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "success"})
		return

	case "unlock", "lock", "wake":
		if r.Method != http.MethodPost {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		commandType := map[string]string{
			"unlock": "unlock_device",
			"lock":   "lock_device",
			"wake":   "wake_device",
		}[action]
		output, err := s.executeDeviceCommand(r.Context(), deviceID, commandType, map[string]interface{}{})
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]interface{}{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]interface{}{"status": "success", "result": output})
		return

	case "mode":
		if r.Method != http.MethodPost {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Mode string `json:"mode"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid request body"})
			return
		}
		if req.Mode != "auto" && req.Mode != "consent" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "mode must be 'auto' or 'consent'"})
			return
		}
		output, err := s.executeDeviceCommand(r.Context(), deviceID, "set_control_mode", map[string]interface{}{"mode": req.Mode})
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]interface{}{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]interface{}{"status": "success", "result": output})
		return

	case "permissions":
		if r.Method != http.MethodPost {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Package    string `json:"package"`
			Permission string `json:"permission"`
			Grant      bool   `json:"grant"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid request body"})
			return
		}
		if req.Package == "" || req.Permission == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "package and permission are required"})
			return
		}
		commandType := "grant_permission"
		if !req.Grant {
			commandType = "revoke_permission"
		}
		output, err := s.executeDeviceCommand(r.Context(), deviceID, commandType, map[string]interface{}{
			"package":    req.Package,
			"permission": req.Permission,
		})
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]interface{}{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]interface{}{"status": "success", "result": output})
		return

	default:
		http.NotFound(w, r)
	}
}

// handleNotificationIngest recibe notificaciones reenviadas de forma directa
// (HTTP POST) por el cliente Android, incluso sin sesión WebSocket activa.
func (s *Server) handleNotificationIngest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var n models.NotificationRecord
	if err := json.NewDecoder(r.Body).Decode(&n); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid notification payload: " + err.Error()})
		return
	}
	deviceID, ok := s.deviceFor(w, r, n.DeviceID)
	if !ok {
		return
	}
	n.DeviceID = deviceID
	if err := s.db.InsertNotification(&n); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to store notification: " + err.Error()})
		return
	}
	_ = s.db.UpdateDeviceStatus(n.DeviceID, "online")
	writeJSON(w, http.StatusCreated, map[string]interface{}{"status": "success"})
}

// handleSmsIngest recibe SMS reenviados de forma directa por el cliente Android.
func (s *Server) handleSmsIngest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var m models.SmsMessage
	if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid sms payload: " + err.Error()})
		return
	}
	deviceID, ok := s.deviceFor(w, r, m.DeviceID)
	if !ok {
		return
	}
	m.DeviceID = deviceID
	if err := s.db.InsertSms(&m); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to store sms: " + err.Error()})
		return
	}
	_ = s.db.UpdateDeviceStatus(m.DeviceID, "online")
	writeJSON(w, http.StatusCreated, map[string]interface{}{"status": "success"})
}

func (s *Server) executeDeviceCommand(ctx context.Context, deviceID, commandType string, payload map[string]interface{}) (string, error) {
	if !s.hub.EnsureOnline(deviceID, 25*time.Second) {
		return "", fmt.Errorf("device %s is offline and could not be woken", deviceID)
	}

	cmd := &models.Command{
		ID:        uuid.New().String(),
		Actor:     auth.ActorFrom(ctx),
		DeviceID:  deviceID,
		Type:      commandType,
		Payload:   payload,
		CreatedAt: time.Now(),
	}

	res, err := s.hub.SendCommand(cmd, 25*time.Second)
	if err != nil {
		return "", err
	}
	if res.ExitCode != 0 {
		errMsg := res.Error
		if errMsg == "" {
			errMsg = "device returned a non-zero exit code"
		}
		return "", fmt.Errorf("%s", errMsg)
	}
	return res.Output, nil
}

func (s *Server) collectLiveNotifications(ctx context.Context, deviceID string, limit int) ([]models.NotificationRecord, error) {
	output, err := s.executeDeviceCommand(ctx, deviceID, "get_notifications", map[string]interface{}{"limit": limit})
	if err != nil {
		return nil, err
	}

	var records []models.NotificationRecord
	if err := json.Unmarshal([]byte(output), &records); err != nil {
		return nil, fmt.Errorf("failed to parse live notifications: %w", err)
	}

	for i := range records {
		if records[i].DeviceID == "" {
			records[i].DeviceID = deviceID
		}
		_ = s.db.InsertNotification(&records[i])
	}
	_ = s.db.UpdateDeviceStatus(deviceID, "online")
	return records, nil
}

func (s *Server) collectLiveSms(ctx context.Context, deviceID string, limit int) ([]models.SmsMessage, error) {
	output, err := s.executeDeviceCommand(ctx, deviceID, "get_sms", map[string]interface{}{"limit": limit})
	if err != nil {
		return nil, err
	}

	var messages []models.SmsMessage
	if err := json.Unmarshal([]byte(output), &messages); err != nil {
		return nil, fmt.Errorf("failed to parse live sms: %w", err)
	}

	for i := range messages {
		if messages[i].DeviceID == "" {
			messages[i].DeviceID = deviceID
		}
		_ = s.db.InsertSms(&messages[i])
	}
	_ = s.db.UpdateDeviceStatus(deviceID, "online")
	return messages, nil
}

func parseLimit(r *http.Request, fallback int) int {
	limitStr := r.URL.Query().Get("limit")
	if limitStr == "" {
		return fallback
	}
	if l, err := strconv.Atoi(limitStr); err == nil && l > 0 {
		return l
	}
	return fallback
}

// annotateDevices sets live status (WebSocket hub) and the pause flag.
func (s *Server) annotateDevices(devices []models.Device) {
	st, _ := s.db.GetControlState()
	paused := map[string]bool{}
	if st != nil {
		for _, id := range st.PausedDevices {
			paused[id] = true
		}
	}
	for i := range devices {
		if s.hub.IsDeviceOnline(devices[i].ID) {
			devices[i].Status = "online"
		} else {
			devices[i].Status = "offline"
		}
		devices[i].Paused = paused[devices[i].ID] || (st != nil && st.PausedAll)
	}
}

// handleCommandList: GET /api/v1/commands?device_id=&limit=&before=RFC3339&preview=N
// is the audit trail of everything sent to the devices.
func (s *Server) handleCommandList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var before time.Time
	if b := r.URL.Query().Get("before"); b != "" {
		t, err := time.Parse(time.RFC3339Nano, b)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "before must be RFC3339"})
			return
		}
		before = t
	}
	preview := 2000
	if p, err := strconv.Atoi(r.URL.Query().Get("preview")); err == nil && p >= 0 && p <= 200000 {
		preview = p
	}
	cmds, err := s.db.ListCommands(r.URL.Query().Get("device_id"), parseLimit(r, 100), before, preview)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, cmds)
}

// handleControl: GET the pause state; POST {"paused": bool, "device_id": "" | id}.
func (s *Server) handleControl(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
	case http.MethodPost:
		var req struct {
			Paused   bool   `json:"paused"`
			DeviceID string `json:"device_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid request body"})
			return
		}
		if err := s.db.SetPaused(strings.TrimSpace(req.DeviceID), req.Paused); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	st, err := s.db.GetControlState()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleCommands(w http.ResponseWriter, r *http.Request) {
	// /api/v1/commands/{id}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) != 4 || r.Method != http.MethodGet {
		http.Error(w, "Invalid command path or method", http.StatusBadRequest)
		return
	}

	cmdID := parts[3]
	cmd, err := s.db.GetCommand(cmdID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if cmd == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Command not found"})
		return
	}

	writeJSON(w, http.StatusOK, cmd)
}

// handleMCPTools lists the tools for plain REST callers (MCP clients use /mcp).
func (s *Server) handleMCPTools(w http.ResponseWriter, r *http.Request) {
	tools := make([]map[string]any, 0, len(toolDefs))
	for _, t := range toolDefs {
		tools = append(tools, map[string]any{"name": t.Name, "description": t.Description, "inputSchema": t.schema()})
	}
	writeJSON(w, http.StatusOK, map[string]any{"tools": tools})
}

// handleMCPToolCall runs a tool for plain REST callers: {"name", "arguments"}.
func (s *Server) handleMCPToolCall(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid request body"})
		return
	}
	res, err := s.runTool(r.Context(), req.Name, req.Arguments)
	if err != nil {
		status := http.StatusBadGateway
		if te, ok := err.(*toolError); ok {
			status = te.status
		}
		writeJSON(w, status, map[string]string{"error": err.Error()})
		return
	}
	if res.Image != nil {
		writeJSON(w, http.StatusOK, map[string]any{"result": res.Data, "text": res.Text,
			"mime": res.ImageMIME, "image_base64": base64.StdEncoding.EncodeToString(res.Image)})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"result": res.Data})
}

func writeJSON(w http.ResponseWriter, status int, data interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}
