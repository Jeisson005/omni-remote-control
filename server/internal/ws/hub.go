package ws

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/Jeisson005/omni-remote-control/server/internal/auth"
	"github.com/Jeisson005/omni-remote-control/server/internal/db"
	"github.com/Jeisson005/omni-remote-control/server/internal/models"
	"github.com/Jeisson005/omni-remote-control/server/internal/push"
	"github.com/gorilla/websocket"
)

var upgrader = websocket.Upgrader{
	ReadBufferSize:  1024 * 16,
	WriteBufferSize: 1024 * 16,
	CheckOrigin: func(r *http.Request) bool {
		return true // devices are native agents, not browsers; they authenticate with a token
	},
}

const (
	pingInterval = 25 * time.Second // keeps the connection (and nginx) alive
	readTimeout  = 70 * time.Second // > pingInterval: a missing pong drops the device
	maxMessage   = 32 << 20         // screenshots travel as base64 in command responses
)

type DeviceConn struct {
	DeviceID string
	Token    *db.DeviceToken
	Conn     *websocket.Conn
	SendChan chan []byte
	mu       sync.Mutex
}

type Hub struct {
	db              *db.DB
	push            *push.Client
	auth            *auth.Auth
	clients         map[string]*DeviceConn // deviceID -> DeviceConn
	clientsMu       sync.RWMutex
	pendingCommands map[string]chan *models.Command // commandID -> chan
	cmdMu           sync.RWMutex
}

func NewHub(database *db.DB, pushClient *push.Client, a *auth.Auth) *Hub {
	return &Hub{
		db:              database,
		push:            pushClient,
		auth:            a,
		clients:         make(map[string]*DeviceConn),
		pendingCommands: make(map[string]chan *models.Command),
	}
}

func (h *Hub) HandleWebSocket(w http.ResponseWriter, r *http.Request) {
	token := h.auth.Device(r)
	if token == nil {
		log.Printf("Rejected device WebSocket from %s: missing or invalid token", r.Header.Get("X-Real-IP"))
		auth.Unauthorized(w)
		return
	}

	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("Error upgrading to websocket: %v", err)
		return
	}

	devConn := &DeviceConn{
		Token:    token,
		Conn:     conn,
		SendChan: make(chan []byte, 64),
	}

	go devConn.writePump()
	h.readPump(devConn)
}

func (c *DeviceConn) writePump() {
	ticker := time.NewTicker(pingInterval)
	defer func() {
		ticker.Stop()
		c.Conn.Close()
	}()
	for {
		select {
		case msg, ok := <-c.SendChan:
			if !ok {
				return
			}
			c.mu.Lock()
			c.Conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			err := c.Conn.WriteMessage(websocket.TextMessage, msg)
			c.mu.Unlock()
			if err != nil {
				log.Printf("Error writing message to device %s: %v", c.DeviceID, err)
				return
			}
		case <-ticker.C:
			c.mu.Lock()
			err := c.Conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(10*time.Second))
			c.mu.Unlock()
			if err != nil {
				return
			}
		}
	}
}

func (h *Hub) readPump(devConn *DeviceConn) {
	defer func() {
		devConn.Conn.Close()
		close(devConn.SendChan)
		if devConn.DeviceID != "" {
			// A reconnect may already have replaced this connection: only the
			// current one may remove the device or mark it offline.
			h.clientsMu.Lock()
			current := h.clients[devConn.DeviceID] == devConn
			if current {
				delete(h.clients, devConn.DeviceID)
			}
			h.clientsMu.Unlock()

			if current {
				_ = h.db.UpdateDeviceStatus(devConn.DeviceID, "offline")
				log.Printf("Device disconnected: %s", devConn.DeviceID)
			}
		}
	}()

	devConn.Conn.SetReadLimit(maxMessage)
	devConn.Conn.SetReadDeadline(time.Now().Add(readTimeout))
	devConn.Conn.SetPongHandler(func(string) error {
		devConn.Conn.SetReadDeadline(time.Now().Add(readTimeout))
		return nil
	})

	for {
		_, message, err := devConn.Conn.ReadMessage()
		if err != nil {
			if websocket.IsUnexpectedCloseError(err, websocket.CloseGoingAway, websocket.CloseAbnormalClosure) {
				log.Printf("WS error for device %s: %v", devConn.DeviceID, err)
			}
			break
		}

		devConn.Conn.SetReadDeadline(time.Now().Add(readTimeout))

		var wsMsg models.WSMessage
		if err := json.Unmarshal(message, &wsMsg); err != nil {
			log.Printf("Invalid WS message format: %v", err)
			continue
		}

		h.handleMessage(devConn, &wsMsg)
	}
}

func (h *Hub) handleMessage(devConn *DeviceConn, msg *models.WSMessage) {
	// Everything but register and ping needs a registered (bound) device; the
	// device id always comes from the connection, never from the message.
	if devConn.DeviceID == "" && msg.Type != "register" && msg.Type != "ping" {
		return
	}
	switch msg.Type {
	case "register":
		type RegisterPayload struct {
			Device     models.Device           `json:"device"`
			SystemInfo models.DeviceSystemInfo `json:"system_info"`
		}

		var payload RegisterPayload
		if err := json.Unmarshal(msg.Payload, &payload); err != nil {
			log.Printf("Failed to unmarshal register payload: %v", err)
			return
		}

		if err := h.db.BindDeviceToken(devConn.Token, payload.Device.ID); err != nil {
			log.Printf("Rejected register of %q with token %q: %v", payload.Device.ID, devConn.Token.Name, err)
			_ = devConn.Conn.WriteControl(websocket.CloseMessage,
				websocket.FormatCloseMessage(websocket.ClosePolicyViolation, "token bound to another device"),
				time.Now().Add(5*time.Second))
			devConn.Conn.Close()
			return
		}
		if devConn.DeviceID != "" && devConn.DeviceID != payload.Device.ID {
			return
		}
		devConn.DeviceID = payload.Device.ID
		payload.Device.Status = "online"
		payload.SystemInfo.DeviceID = payload.Device.ID

		if err := h.db.UpsertDevice(&payload.Device); err != nil {
			log.Printf("Error registering device: %v", err)
		}
		if err := h.db.UpsertSystemInfo(&payload.SystemInfo); err != nil {
			log.Printf("Error registering system info: %v", err)
		}

		h.clientsMu.Lock()
		old := h.clients[devConn.DeviceID]
		h.clients[devConn.DeviceID] = devConn
		h.clientsMu.Unlock()
		if old != nil && old != devConn {
			old.Conn.Close() // stale connection of the same device
		}

		log.Printf("Registered device successfully: %s (%s - %s)", payload.Device.ID, payload.Device.Hostname, payload.Device.OS)

		// Enviar confirmación de registro
		ack, _ := json.Marshal(models.WSMessage{Type: "registered_ack"})
		devConn.SendChan <- ack

	case "telemetry":
		var metric models.TelemetryMetric
		if err := json.Unmarshal(msg.Payload, &metric); err != nil {
			log.Printf("Failed to unmarshal telemetry payload: %v", err)
			return
		}

		metric.DeviceID = devConn.DeviceID
		if metric.RecordedAt.IsZero() {
			metric.RecordedAt = time.Now()
		}

		if err := h.db.InsertTelemetry(&metric); err != nil {
			log.Printf("Error storing telemetry: %v", err)
		}
		_ = h.db.UpdateDeviceStatus(devConn.DeviceID, "online")

	case "event":
		var ev models.DeviceEvent
		if err := json.Unmarshal(msg.Payload, &ev); err != nil {
			log.Printf("Failed to unmarshal event payload: %v", err)
			return
		}

		ev.DeviceID = devConn.DeviceID
		if ev.CreatedAt.IsZero() {
			ev.CreatedAt = time.Now()
		}

		if err := h.db.InsertEvent(&ev); err != nil {
			log.Printf("Error storing event: %v", err)
		} else {
			log.Printf("Device event recorded [%s]: %s (%s) - %s", ev.DeviceID, ev.EventType, ev.Severity, ev.Message)
		}

		if ev.EventType == "client_stopping" {
			_ = h.db.UpdateDeviceStatus(devConn.DeviceID, "offline")
		} else {
			_ = h.db.UpdateDeviceStatus(devConn.DeviceID, "online")
		}

	case "command_response":
		var cmd models.Command
		if err := json.Unmarshal(msg.Payload, &cmd); err != nil {
			log.Printf("Failed to unmarshal command response: %v", err)
			return
		}

		if cmd.ID == "" {
			cmd.ID = msg.CommandID
		}
		orig, err := h.db.GetCommand(cmd.ID)
		if err != nil || orig == nil || orig.DeviceID != devConn.DeviceID {
			log.Printf("Ignoring response for unknown or foreign command %q from %s", cmd.ID, devConn.DeviceID)
			return
		}

		// The database keeps an audit trail, not blobs: screenshots and huge
		// outputs are summarized there; the waiting caller gets them whole.
		stored := cmd
		if orig.Type == "gui_screenshot" && stored.Output != "" {
			stored.Output = fmt.Sprintf("[screenshot: %d bytes of base64, not stored]", len(stored.Output))
		} else if len(stored.Output) > 1<<20 {
			stored.Output = stored.Output[:1<<20] + "\n[truncated]"
		}
		_ = h.db.UpdateCommand(&stored)

		now := time.Now()
		orig.Status, orig.ExitCode, orig.Output, orig.Error, orig.CompletedAt = cmd.Status, cmd.ExitCode, cmd.Output, cmd.Error, &now
		cmd = *orig

		h.cmdMu.Lock()
		if ch, exists := h.pendingCommands[cmd.ID]; exists {
			select {
			case ch <- &cmd:
			default:
			}
			delete(h.pendingCommands, cmd.ID)
		}
		h.cmdMu.Unlock()

	case "fcm_token":
		var payload struct {
			Token string `json:"token"`
		}
		if err := json.Unmarshal(msg.Payload, &payload); err != nil {
			log.Printf("Failed to unmarshal fcm_token payload: %v", err)
			return
		}
		if payload.Token == "" {
			return
		}
		if err := h.db.UpdateDeviceFCMToken(devConn.DeviceID, payload.Token); err != nil {
			log.Printf("Error storing FCM token for %s: %v", devConn.DeviceID, err)
		} else {
			log.Printf("FCM token updated for device %s", devConn.DeviceID)
		}

	case "notification":
		var n models.NotificationRecord
		if err := json.Unmarshal(msg.Payload, &n); err != nil {
			log.Printf("Failed to unmarshal notification payload: %v", err)
			return
		}
		n.DeviceID = devConn.DeviceID
		if err := h.db.InsertNotification(&n); err != nil {
			log.Printf("Error storing notification for %s: %v", devConn.DeviceID, err)
		}

	case "sms":
		var s models.SmsMessage
		if err := json.Unmarshal(msg.Payload, &s); err != nil {
			log.Printf("Failed to unmarshal sms payload: %v", err)
			return
		}
		s.DeviceID = devConn.DeviceID
		if err := h.db.InsertSms(&s); err != nil {
			log.Printf("Error storing sms for %s: %v", devConn.DeviceID, err)
		}

	case "notifications_sync":
		var payload struct {
			Notifications []models.NotificationRecord `json:"notifications"`
		}
		if err := json.Unmarshal(msg.Payload, &payload); err != nil {
			log.Printf("Failed to unmarshal notifications_sync payload: %v", err)
			return
		}
		for i := range payload.Notifications {
			n := payload.Notifications[i]
			n.DeviceID = devConn.DeviceID
			if err := h.db.InsertNotification(&n); err != nil {
				log.Printf("Error storing synced notification: %v", err)
			}
		}
		log.Printf("Synced %d notifications from device %s", len(payload.Notifications), devConn.DeviceID)

	case "sms_sync":
		var payload struct {
			Messages []models.SmsMessage `json:"messages"`
		}
		if err := json.Unmarshal(msg.Payload, &payload); err != nil {
			log.Printf("Failed to unmarshal sms_sync payload: %v", err)
			return
		}
		for i := range payload.Messages {
			s := payload.Messages[i]
			s.DeviceID = devConn.DeviceID
			if err := h.db.InsertSms(&s); err != nil {
				log.Printf("Error storing synced sms: %v", err)
			}
		}
		log.Printf("Synced %d SMS from device %s", len(payload.Messages), devConn.DeviceID)

	case "ping":
		pong, _ := json.Marshal(models.WSMessage{Type: "pong"})
		select {
		case devConn.SendChan <- pong:
		default:
		}
	}
}

// ErrPaused is returned while remote control of the device is paused.
var ErrPaused = fmt.Errorf("remote control is paused by Jeisson (omni panel); do not retry until he resumes it")

func (h *Hub) SendCommand(cmd *models.Command, timeout time.Duration) (*models.Command, error) {
	// The pause stops AI agents and scripts; the panel (Jeisson) keeps control.
	if cmd.Actor != "panel" && h.db.IsPaused(cmd.DeviceID) {
		cmd.Status = "blocked"
		cmd.Error = ErrPaused.Error()
		_ = h.db.InsertCommand(cmd)
		return cmd, ErrPaused
	}

	h.clientsMu.RLock()
	devConn, exists := h.clients[cmd.DeviceID]
	h.clientsMu.RUnlock()

	if !exists {
		cmd.Status = "failed"
		cmd.Error = "device is offline or not connected"
		_ = h.db.InsertCommand(cmd)
		return cmd, fmt.Errorf("device %s is offline", cmd.DeviceID)
	}

	cmd.Status = "pending"
	if err := h.db.InsertCommand(cmd); err != nil {
		return nil, fmt.Errorf("could not insert command: %w", err)
	}

	respChan := make(chan *models.Command, 1)
	h.cmdMu.Lock()
	h.pendingCommands[cmd.ID] = respChan
	h.cmdMu.Unlock()

	defer func() {
		h.cmdMu.Lock()
		delete(h.pendingCommands, cmd.ID)
		h.cmdMu.Unlock()
	}()

	payloadBytes, _ := json.Marshal(cmd)
	msg := models.WSMessage{
		Type:      "command_request",
		DeviceID:  cmd.DeviceID,
		CommandID: cmd.ID,
		Payload:   payloadBytes,
	}

	msgBytes, err := json.Marshal(msg)
	if err != nil {
		return nil, err
	}

	select {
	case devConn.SendChan <- msgBytes:
	case <-time.After(3 * time.Second):
		cmd.Status = "failed"
		cmd.Error = "failed to send command to device queue"
		_ = h.db.UpdateCommand(cmd)
		return cmd, fmt.Errorf("timeout dispatching command to device")
	}

	if timeout <= 0 {
		return cmd, nil
	}

	select {
	case res := <-respChan:
		return res, nil
	case <-time.After(timeout):
		cmd.Status = "timeout"
		cmd.Error = fmt.Sprintf("command timed out after %v", timeout)
		_ = h.db.UpdateCommand(cmd)
		return cmd, fmt.Errorf("timeout waiting for device response")
	}
}

// Disconnect closes the device's connection (e.g. after revoking its token).
func (h *Hub) Disconnect(deviceID string) {
	h.clientsMu.RLock()
	c := h.clients[deviceID]
	h.clientsMu.RUnlock()
	if c != nil {
		c.Conn.Close()
	}
}

func (h *Hub) IsDeviceOnline(deviceID string) bool {
	h.clientsMu.RLock()
	defer h.clientsMu.RUnlock()
	_, exists := h.clients[deviceID]
	return exists
}

// WakeDevice envía un push FCM de alta prioridad al dispositivo para que abra
// su sesión WebSocket (útil en clientes Android Doze-friendly). Es no-op si el
// dispositivo ya está online o si FCM no está configurado.
func (h *Hub) WakeDevice(deviceID string) {
	if h.IsDeviceOnline(deviceID) {
		return
	}
	if !h.push.Enabled() {
		return
	}

	token, err := h.db.GetDeviceFCMToken(deviceID)
	if err != nil {
		log.Printf("Could not retrieve FCM token for %s: %v", deviceID, err)
		return
	}
	if token == "" {
		log.Printf("Device %s has no FCM token registered; cannot wake remotely", deviceID)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()

	if err := h.push.SendWake(ctx, token, map[string]string{"action": "START_CONTROL"}); err != nil {
		log.Printf("Failed to send wake push to %s: %v", deviceID, err)
		return
	}
	log.Printf("Wake push sent to device %s", deviceID)
}

// EnsureOnline despierta al dispositivo (si es necesario) y espera hasta que su
// conexión WebSocket esté registrada, o hasta agotar el timeout.
func (h *Hub) EnsureOnline(deviceID string, timeout time.Duration) bool {
	if h.IsDeviceOnline(deviceID) {
		return true
	}

	h.WakeDevice(deviceID)

	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if h.IsDeviceOnline(deviceID) {
			return true
		}
		time.Sleep(500 * time.Millisecond)
	}
	return h.IsDeviceOnline(deviceID)
}
