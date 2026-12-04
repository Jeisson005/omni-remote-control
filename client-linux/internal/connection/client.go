package connection

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Jeisson005/omni-remote-control/client-linux/internal/browser"
	"github.com/Jeisson005/omni-remote-control/client-linux/internal/config"
	"github.com/Jeisson005/omni-remote-control/client-linux/internal/events"
	"github.com/Jeisson005/omni-remote-control/client-linux/internal/executor"
	"github.com/Jeisson005/omni-remote-control/client-linux/internal/gui"
	"github.com/Jeisson005/omni-remote-control/client-linux/internal/metrics"
	"github.com/Jeisson005/omni-remote-control/client-linux/internal/overlay"
	"github.com/Jeisson005/omni-remote-control/client-linux/internal/sysinfo"
	"github.com/gorilla/websocket"
)

type WSMessage struct {
	Type      string          `json:"type"`
	DeviceID  string          `json:"device_id,omitempty"`
	CommandID string          `json:"command_id,omitempty"`
	Payload   json.RawMessage `json:"payload,omitempty"`
}

type AgentClient struct {
	cfg       *config.Config
	gui       *gui.GUIController
	collector *metrics.Collector
	monitor   *events.Monitor
	overlay   *overlay.SessionOverlay
	conn      *websocket.Conn
	connMu    sync.Mutex
	stopChan  chan struct{}
	monOnce   sync.Once
}

func NewAgentClient(cfg *config.Config) *AgentClient {
	mon := events.NewMonitor(cfg.DeviceID)
	client := &AgentClient{
		cfg:       cfg,
		gui:       gui.NewGUIController(),
		collector: metrics.NewCollector(),
		monitor:   mon,
		overlay:   overlay.NewSessionOverlay(),
		stopChan:  make(chan struct{}),
	}
	mon.AddListener(func(ev *events.DeviceEvent) {
		_ = client.SendEvent(ev)
	})
	return client
}

func (a *AgentClient) Start(ctx context.Context) {
	log.Printf("Starting Omni Agent for device: %s (%s)", a.cfg.DeviceID, a.cfg.DeviceName)
	defer a.overlay.Close()

	for {
		select {
		case <-ctx.Done():
			log.Println("Agent stopping...")
			return
		case <-a.stopChan:
			return
		default:
			err := a.connectAndRun(ctx)
			if err != nil {
				log.Printf("Connection error: %v. Reconnecting in 3 seconds...", err)
			}
			select {
			case <-time.After(3 * time.Second):
			case <-ctx.Done():
				return
			}
		}
	}
}

func (a *AgentClient) connectAndRun(ctx context.Context) error {
	u, err := url.Parse(a.cfg.ServerURL)
	if err != nil {
		return err
	}

	log.Printf("Connecting to server at %s ...", u.String())
	header := http.Header{}
	if a.cfg.Token != "" {
		header.Set("Authorization", "Bearer "+a.cfg.Token)
	}
	conn, resp, err := websocket.DefaultDialer.DialContext(ctx, u.String(), header)
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusUnauthorized {
			log.Printf("Server rejected the device token (401): check OMNI_TOKEN")
			// Back off: a revoked/missing token will not fix itself in 3 s.
			select {
			case <-time.After(60 * time.Second):
			case <-ctx.Done():
			}
		}
		return err
	}

	a.connMu.Lock()
	a.conn = conn
	a.connMu.Unlock()

	defer func() {
		a.connMu.Lock()
		if a.conn != nil {
			_ = a.conn.Close()
			a.conn = nil
		}
		a.connMu.Unlock()
	}()

	log.Println("Connected to server successfully")

	// 1. Send initial registration & static telemetry
	if err := a.sendRegistration(); err != nil {
		return err
	}

	// 2. Emit initial client_started event
	a.monitor.Emit("client_started", "info", "Agente iniciado y conectado exitosamente", map[string]interface{}{
		"version":     a.cfg.AgentVersion,
		"device_name": a.cfg.DeviceName,
	})
	a.monOnce.Do(func() { go a.monitor.Start(ctx) })

	// 3. Start heartbeat & dynamic metrics tickers
	heartbeatTicker := time.NewTicker(a.cfg.HeartbeatInterval)
	defer heartbeatTicker.Stop()

	metricsTicker := time.NewTicker(a.cfg.MetricsInterval)
	defer metricsTicker.Stop()

	// Immediately send first dynamic telemetry snapshot
	_ = a.sendDynamicTelemetry()

	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			_, message, err := conn.ReadMessage()
			if err != nil {
				log.Printf("Read error from server: %v", err)
				if websocket.IsCloseError(err, websocket.ClosePolicyViolation) {
					// Token bound to another device: retrying fast will not help.
					log.Printf("Server refused this device's token; retrying in 60 s")
					select {
					case <-time.After(60 * time.Second):
					case <-ctx.Done():
					}
				}
				return
			}

			var wsMsg WSMessage
			if err := json.Unmarshal(message, &wsMsg); err != nil {
				log.Printf("Failed to unmarshal server message: %v", err)
				continue
			}

			go a.handleServerMessage(&wsMsg)
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-done:
			return nil
		case <-heartbeatTicker.C:
			log.Println("Sending periodic static heartbeat telemetry...")
			if err := a.sendRegistration(); err != nil {
				log.Printf("Failed to send static heartbeat: %v", err)
				return err
			}
		case <-metricsTicker.C:
			if err := a.sendDynamicTelemetry(); err != nil {
				log.Printf("Failed to send dynamic telemetry: %v", err)
				return err
			}
		}
	}
}

func (a *AgentClient) sendRegistration() error {
	info := sysinfo.Collect(a.cfg.DeviceID, a.cfg.AgentVersion)

	regData := map[string]interface{}{
		"device": map[string]interface{}{
			"id":       a.cfg.DeviceID,
			"name":     a.cfg.DeviceName,
			"hostname": a.cfg.DeviceName,
			"os":       "linux",
			"platform": info.OSVersion,
			"status":   "online",
		},
		"system_info": info,
	}

	payloadBytes, _ := json.Marshal(regData)
	msg := WSMessage{
		Type:     "register",
		DeviceID: a.cfg.DeviceID,
		Payload:  payloadBytes,
	}

	return a.sendWSMessage(&msg)
}

func (a *AgentClient) sendDynamicTelemetry() error {
	data := a.collector.Collect(a.cfg.DeviceID)
	payloadBytes, _ := json.Marshal(data)

	msg := WSMessage{
		Type:     "telemetry",
		DeviceID: a.cfg.DeviceID,
		Payload:  payloadBytes,
	}

	return a.sendWSMessage(&msg)
}

func (a *AgentClient) handleServerMessage(msg *WSMessage) {
	switch msg.Type {
	case "registered_ack":
		log.Println("Server acknowledged registration")

	case "ping":
		pong := WSMessage{Type: "pong"}
		_ = a.sendWSMessage(&pong)

	case "command_request":
		var cmdReq struct {
			ID      string                 `json:"id"`
			Type    string                 `json:"type"`
			Payload map[string]interface{} `json:"payload"`
		}

		if err := json.Unmarshal(msg.Payload, &cmdReq); err != nil {
			log.Printf("Invalid command payload: %v", err)
			return
		}

		log.Printf("Executing command [%s] of type [%s]", cmdReq.ID, cmdReq.Type)

		var res *executor.ExecutionResult
		if strings.HasPrefix(cmdReq.Type, "gui_") {
			action := strings.TrimPrefix(cmdReq.Type, "gui_")
			if action == "screenshot" {
				// Hide the banner during the capture, show it again right after.
				a.overlay.Hide()
				res = a.gui.ExecuteGUIAction(action, cmdReq.Payload)
				a.overlay.NotifyActivity("captura de pantalla")
			} else {
				a.overlay.NotifyActivity("GUI " + action)
				res = a.gui.ExecuteGUIAction(action, cmdReq.Payload)
			}
		} else if cmdReq.Type == "shell" {
			cmdStr, _ := cmdReq.Payload["command"].(string)
			a.overlay.NotifyActivity("terminal: " + asciiLabel(cmdStr))
			timeoutSec := 30
			if t, ok := cmdReq.Payload["timeout"].(float64); ok && t > 0 {
				timeoutSec = int(t)
			}
			res = executor.ExecuteShell(cmdStr, time.Duration(timeoutSec)*time.Second)
		} else if cmdReq.Type == "browser" {
			action, _ := cmdReq.Payload["action"].(string)
			a.overlay.NotifyActivity("navegador: " + action)
			res = browser.Execute(cmdReq.Payload)
		} else if cmdReq.Type == "collect_telemetry" || cmdReq.Type == "telemetry" {
			data := a.collector.Collect(a.cfg.DeviceID)
			jsonData, err := json.Marshal(data)
			if err != nil {
				res = &executor.ExecutionResult{
					ExitCode: 1,
					Error:    "failed to marshal telemetry: " + err.Error(),
				}
			} else {
				res = &executor.ExecutionResult{
					ExitCode: 0,
					Output:   string(jsonData),
				}
			}
		} else {
			res = &executor.ExecutionResult{
				ExitCode: 1,
				Error:    "unsupported command type: " + cmdReq.Type,
			}
		}

		status := "completed"
		if res.ExitCode != 0 {
			status = "failed"
		}

		respData := map[string]interface{}{
			"id":        cmdReq.ID,
			"device_id": a.cfg.DeviceID,
			"status":    status,
			"exit_code": res.ExitCode,
			"output":    res.Output,
			"error":     res.Error,
		}

		respBytes, _ := json.Marshal(respData)
		replyMsg := WSMessage{
			Type:      "command_response",
			DeviceID:  a.cfg.DeviceID,
			CommandID: cmdReq.ID,
			Payload:   respBytes,
		}

		_ = a.sendWSMessage(&replyMsg)
		log.Printf("Finished command [%s] with status: %s (exit code: %d)", cmdReq.ID, status, res.ExitCode)
	}
}

// asciiLabel keeps the banner text drawable with the X11 core font.
func asciiLabel(s string) string {
	out := make([]rune, 0, len(s))
	for _, r := range s {
		switch {
		case r == '\n' || r == '\t':
			out = append(out, ' ')
		case r >= 32 && r < 127:
			out = append(out, r)
		}
		if len(out) >= 60 {
			break
		}
	}
	return string(out)
}

func (a *AgentClient) sendWSMessage(msg *WSMessage) error {
	a.connMu.Lock()
	defer a.connMu.Unlock()

	if a.conn == nil {
		return nil
	}

	data, err := json.Marshal(msg)
	if err != nil {
		return err
	}

	a.conn.SetWriteDeadline(time.Now().Add(30 * time.Second)) // screenshots can be several MB
	return a.conn.WriteMessage(websocket.TextMessage, data)
}

func (a *AgentClient) SendEvent(ev *events.DeviceEvent) error {
	payloadBytes, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	msg := WSMessage{
		Type:     "event",
		DeviceID: a.cfg.DeviceID,
		Payload:  payloadBytes,
	}
	return a.sendWSMessage(&msg)
}

func (a *AgentClient) SendStoppingEvent() {
	ev := &events.DeviceEvent{
		DeviceID:  a.cfg.DeviceID,
		EventType: "client_stopping",
		Severity:  "info",
		Message:   "Agente deteniéndose por señal de apagado",
		CreatedAt: time.Now().UTC(),
	}
	_ = a.SendEvent(ev)
}
