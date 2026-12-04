package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Jeisson005/omni-remote-control/server/internal/auth"
	"github.com/Jeisson005/omni-remote-control/server/internal/models"
	"github.com/google/uuid"
)

// Tools are served twice with the same definitions and logic: as a real MCP
// server (POST /mcp, see mcp.go) and as plain REST (/api/v1/mcp/tools[/call]).

const (
	defaultShellTimeout = 30
	maxShellTimeout     = 600
	maxToolOutput       = 200_000 // characters of command output returned to a caller
)

type toolDef struct {
	Name        string
	Description string
	Properties  map[string]any
	Required    []string
}

func prop(typ, desc string) map[string]any { return map[string]any{"type": typ, "description": desc} }

var deviceIDProp = prop("string", "ID del dispositivo (ver list_devices)")

func (t toolDef) schema() map[string]any {
	props := t.Properties
	if props == nil {
		props = map[string]any{}
	}
	s := map[string]any{"type": "object", "properties": props}
	if len(t.Required) > 0 {
		s["required"] = t.Required
	}
	return s
}

var toolDefs = []toolDef{
	{
		Name:        "list_devices",
		Description: "Lista los dispositivos registrados (laptop Linux, Windows, Android) con su ID, sistema, estado online/offline y última conexión. Úsala primero para obtener el device_id.",
	},
	{
		Name:        "get_device_telemetry",
		Description: "Telemetría de un dispositivo: CPU, RAM, disco, batería, red, IP pública, uptime, ventanas abiertas y procesos principales. Con live=true pide una medición fresca al dispositivo (debe estar online); si no, devuelve el historial guardado.",
		Properties: map[string]any{
			"device_id": deviceIDProp,
			"limit":     prop("integer", "Registros históricos a devolver (default 10)"),
			"live":      prop("boolean", "true = medición en vivo ahora mismo"),
		},
		Required: []string{"device_id"},
	},
	{
		Name:        "execute_shell_command",
		Description: "Ejecuta un comando en la terminal del dispositivo (sh en Linux, PowerShell/cmd en Windows) con los permisos del usuario del agente, y devuelve stdout, stderr y código de salida. Preferible a la GUI cuando la tarea se puede hacer por terminal. No tiene entrada interactiva: usa comandos no interactivos.",
		Properties: map[string]any{
			"device_id": deviceIDProp,
			"command":   prop("string", "Comando a ejecutar"),
			"timeout":   prop("integer", fmt.Sprintf("Segundos máximos (default %d, máximo %d)", defaultShellTimeout, maxShellTimeout)),
		},
		Required: []string{"device_id", "command"},
	},
	{
		Name: "control_gui",
		Description: "Controla la interfaz gráfica del dispositivo. PREFERIDO, sin capturas: action=tree lee el árbol de accesibilidad (roles, nombres, límites, acciones y texto); después click_element / type_element / focus_element por element (id del árbol) o por name/role (+ app opcional). " +
			"Solo si el árbol no está disponible o la app no lo expone, usa capturas: get_device_screenshot y luego click/move/type/key con coordenadas reales. " +
			"Otras acciones: click (x, y, button), double_click (x, y), move (x, y), scroll (direction up/down, amount), type (text), key (xdotool: Return, ctrl+l, alt+Tab), list_windows, focus_window (window_id/título), close_window, mouse_location.",
		Properties: map[string]any{
			"device_id":      deviceIDProp,
			"action":         prop("string", "tree, click_element, type_element, focus_element, click, double_click, move, scroll, type, key, list_windows, focus_window, close_window, mouse_location"),
			"element":        prop("string", "ID del elemento devuelto por tree para actuar sobre él"),
			"element_action": prop("string", "Acción del elemento para click_element (p. ej. Click, Activate, Press); por defecto la primera tipo click/press/activate/toggle"),
			"name":           prop("string", "Nombre o texto del elemento a buscar (click_element/type_element/focus_element)"),
			"role":           prop("string", "Rol del elemento a buscar (button, entry, menu item, check box…)"),
			"app":            prop("string", "Nombre de la aplicación (filtra tree y las búsquedas; p. ej. 'Chrome', 'xed')"),
			"text":           prop("string", "Texto a escribir (type o type_element)"),
			"max_depth":      prop("integer", "tree: profundidad máxima (default 6)"),
			"max_nodes":      prop("integer", "tree: máximo de nodos (default 400)"),
			"x":              prop("integer", "Coordenada X en la pantalla real (solo acciones por captura)"),
			"y":              prop("integer", "Coordenada Y en la pantalla real (solo acciones por captura)"),
			"button":         prop("integer", "Botón del ratón para click (1 izquierdo, 2 medio, 3 derecho)"),
			"direction":      prop("string", "up o down (scroll)"),
			"amount":         prop("integer", "Pasos de scroll (default 3)"),
			"key":            prop("string", "Tecla o atajo (key)"),
			"window_id":      prop("string", "ID (de list_windows) o parte del título de la ventana"),
		},
		Required: []string{"device_id", "action"},
	},
	{
		Name: "get_device_screenshot",
		Description: "Captura la pantalla del dispositivo y la devuelve como imagen. Por defecto se reduce a max_width píxeles de ancho (la laptop tiene varios monitores, 4800x1080 en total); " +
			"el texto de la respuesta indica el tamaño real y el factor para convertir coordenadas. Para ver un monitor o zona en detalle, pasa x, y, width, height (en coordenadas reales).",
		Properties: map[string]any{
			"device_id": deviceIDProp,
			"max_width": prop("integer", "Ancho máximo de la imagen devuelta (default 1600; 0 = sin reducir)"),
			"x":         prop("integer", "Recorte: X de la esquina superior izquierda (pantalla real)"),
			"y":         prop("integer", "Recorte: Y de la esquina superior izquierda"),
			"width":     prop("integer", "Recorte: ancho"),
			"height":    prop("integer", "Recorte: alto"),
		},
		Required: []string{"device_id"},
	},
	{
		Name: "browser",
		Description: "Controla el navegador REAL del equipo (Chrome con la extensión browse y las sesiones que el usuario tenga abiertas), sin capturas. Acciones: status; tabs (listar/abrir/cerrar pestañas; arguments {action: \"new\"|\"list\"|\"close\", url, id, group}); " +
			"execute (JavaScript con `page` estilo Playwright: code). Prefiérelo para páginas web antes que las capturas; Steel sigue siendo para automatización aislada en el servidor. Solo en equipos cuya tarjeta muestre 'navegador' disponible.",
		Properties: map[string]any{
			"device_id": deviceIDProp,
			"action":    prop("string", "status, tabs o execute"),
			"code":      prop("string", "JavaScript para execute: recibe page (page.goto, page.click(selector), page.fill(selector, texto), page.evaluate…), context, snapshot(), ref()"),
			"arguments": map[string]any{"type": "object", "description": "Argumentos de tabs (action new/list/close, url, id, group, keepOpen) o de la herramienta para action=call"},
			"tool":      prop("string", "Para action=call: nombre de la herramienta del relé (status, tabs, execute)"),
		},
		Required: []string{"device_id", "action"},
	},
	{
		Name:        "get_device_events",
		Description: "Eventos de un dispositivo: inicio y apagado del agente, conexión y cambios de red, batería baja.",
		Properties: map[string]any{
			"device_id":  deviceIDProp,
			"event_type": prop("string", "Filtro opcional (client_started, client_stopping, network_changed, battery_low...)"),
			"limit":      prop("integer", "Máximo de eventos (default 20)"),
		},
		Required: []string{"device_id"},
	},
	{
		Name:        "get_device_notifications",
		Description: "Android: notificaciones capturadas de otras apps (WhatsApp, correo, bancos...). Con live=true lee las notificaciones activas ahora mismo (el celular debe estar conectado).",
		Properties: map[string]any{
			"device_id": deviceIDProp,
			"limit":     prop("integer", "Máximo (default 50)"),
			"live":      prop("boolean", "true = leer las activas en vivo"),
		},
		Required: []string{"device_id"},
	},
	{
		Name:        "get_device_sms",
		Description: "Android: SMS recibidos (reenviados por el agente) e historial. Con live=true lee la bandeja de entrada en vivo.",
		Properties: map[string]any{
			"device_id": deviceIDProp,
			"limit":     prop("integer", "Máximo (default 50)"),
			"live":      prop("boolean", "true = leer la bandeja en vivo"),
		},
		Required: []string{"device_id"},
	},
	{
		Name:        "send_device_sms",
		Description: "Android: envía un SMS desde el celular. Solo cuando Jeisson lo pida explícitamente.",
		Properties: map[string]any{
			"device_id": deviceIDProp,
			"address":   prop("string", "Número destino"),
			"body":      prop("string", "Texto del mensaje"),
		},
		Required: []string{"device_id", "address", "body"},
	},
	{
		Name:        "notification_action",
		Description: "Android: pulsa un botón de una notificación (Responder, Marcar como leído...) identificada por su key (external_id). Solo cuando Jeisson lo pida.",
		Properties: map[string]any{
			"device_id":    deviceIDProp,
			"key":          prop("string", "Key de la notificación (campo external_id)"),
			"action_index": prop("integer", "Índice del botón (default 0)"),
			"reply_text":   prop("string", "Texto para respuestas directas"),
		},
		Required: []string{"device_id", "key"},
	},
	{
		Name:        "unlock_device",
		Description: "Android: desbloquea la pantalla (requiere una estrategia de desbloqueo configurada en el celular).",
		Properties:  map[string]any{"device_id": deviceIDProp},
		Required:    []string{"device_id"},
	},
	{
		Name:        "lock_device",
		Description: "Android: bloquea la pantalla.",
		Properties:  map[string]any{"device_id": deviceIDProp},
		Required:    []string{"device_id"},
	},
	{
		Name:        "wake_device",
		Description: "Android: enciende la pantalla sin desbloquear.",
		Properties:  map[string]any{"device_id": deviceIDProp},
		Required:    []string{"device_id"},
	},
	{
		Name:        "grant_device_permission",
		Description: "Android: concede o revoca un permiso de una app vía Shizuku (pm grant/revoke).",
		Properties: map[string]any{
			"device_id":  deviceIDProp,
			"package":    prop("string", "Paquete (ej. com.example.app)"),
			"permission": prop("string", "Permiso (ej. android.permission.CAMERA)"),
			"grant":      prop("boolean", "true conceder, false revocar"),
		},
		Required: []string{"device_id", "package", "permission"},
	},
	{
		Name:        "set_device_control_mode",
		Description: "Android: cambia el modo de control ('auto' desatendido o 'consent' con aprobación en el celular). Requiere que el celular permita el cambio remoto.",
		Properties: map[string]any{
			"device_id": deviceIDProp,
			"mode":      prop("string", "'auto' o 'consent'"),
		},
		Required: []string{"device_id", "mode"},
	},
}

// toolResult is what a tool returns: JSON-able data, plus an image for screenshots.
type toolResult struct {
	Data      any
	Image     []byte
	ImageMIME string
	Text      string // human summary (MCP text content next to the image)
}

// toolError carries the HTTP status the REST endpoint should use.
type toolError struct {
	status int
	msg    string
}

func (e *toolError) Error() string { return e.msg }

func badRequest(format string, a ...any) error {
	return &toolError{http.StatusBadRequest, fmt.Sprintf(format, a...)}
}

func argStr(args map[string]any, k string) string {
	v, _ := args[k].(string)
	return strings.TrimSpace(v)
}

func argInt(args map[string]any, k string, def int) int {
	switch v := args[k].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case json.Number:
		if i, err := v.Int64(); err == nil {
			return int(i)
		}
	}
	return def
}

func argBool(args map[string]any, k string) bool {
	v, _ := args[k].(bool)
	return v
}

func truncate(s string) string {
	if len(s) > maxToolOutput {
		return s[:maxToolOutput] + fmt.Sprintf("\n[... truncated, %d characters omitted]", len(s)-maxToolOutput)
	}
	return s
}

// runTool executes one tool for a REST or MCP caller.
func (s *Server) runTool(ctx context.Context, name string, args map[string]any) (*toolResult, error) {
	if args == nil {
		args = map[string]any{}
	}
	deviceID := argStr(args, "device_id")
	if name != "list_devices" && deviceID == "" {
		return nil, badRequest("device_id is required")
	}

	switch name {
	case "list_devices":
		devices, err := s.db.GetDevices()
		if err != nil {
			return nil, err
		}
		s.annotateDevices(devices)
		return &toolResult{Data: devices}, nil

	case "get_device_telemetry":
		if argBool(args, "live") {
			metric, err := s.liveTelemetry(ctx, deviceID)
			if err != nil {
				return nil, err
			}
			return &toolResult{Data: metric}, nil
		}
		metrics, err := s.db.GetTelemetry(deviceID, argInt(args, "limit", 10))
		if err != nil {
			return nil, err
		}
		return &toolResult{Data: metrics}, nil

	case "browser":
		action := argStr(args, "action")
		if action == "" {
			return nil, badRequest("action is required")
		}
		payload := map[string]any{"action": action}
		if code := argStr(args, "code"); code != "" {
			payload["code"] = code
		}
		if t := argStr(args, "tool"); t != "" {
			payload["tool"] = t
		}
		if a, ok := args["arguments"].(map[string]any); ok {
			payload["arguments"] = a
		}
		res, err := s.sendCommand(ctx, deviceID, "browser", payload, 120*time.Second)
		if err != nil {
			return nil, err
		}
		if res.ExitCode != 0 {
			return nil, fmt.Errorf("browser: %s", firstNonEmpty(res.Error, "non-zero exit code"))
		}
		out := strings.TrimSpace(res.Output)
		if out == "" {
			out = "{}"
		}
		if json.Valid([]byte(out)) {
			return &toolResult{Data: json.RawMessage(out)}, nil
		}
		return &toolResult{Data: out}, nil

	case "execute_shell_command":
		command := argStr(args, "command")
		if command == "" {
			return nil, badRequest("command is required")
		}
		timeout := argInt(args, "timeout", defaultShellTimeout)
		if timeout <= 0 {
			timeout = defaultShellTimeout
		}
		if timeout > maxShellTimeout {
			timeout = maxShellTimeout
		}
		res, err := s.sendCommand(ctx, deviceID, "shell", map[string]any{"command": command, "timeout": timeout},
			time.Duration(timeout+10)*time.Second)
		if err != nil {
			return nil, err
		}
		return &toolResult{Data: map[string]any{
			"exit_code": res.ExitCode,
			"stdout":    truncate(res.Output),
			"stderr":    truncate(res.Error),
			"status":    res.Status,
		}}, nil

	case "control_gui":
		action := argStr(args, "action")
		if action == "" {
			return nil, badRequest("action is required")
		}
		payload := map[string]any{}
		for k, v := range args {
			if k != "device_id" && k != "action" {
				payload[k] = v
			}
		}
		res, err := s.sendCommand(ctx, deviceID, "gui_"+action, payload, 30*time.Second)
		if err != nil {
			return nil, err
		}
		if res.ExitCode != 0 {
			return nil, fmt.Errorf("%s failed: %s", action, firstNonEmpty(res.Error, res.Output, "non-zero exit code"))
		}
		return &toolResult{Data: map[string]any{"status": res.Status, "output": truncate(res.Output)}}, nil

	case "get_device_screenshot":
		payload := map[string]any{"max_width": argInt(args, "max_width", 1600)}
		for _, k := range []string{"x", "y", "width", "height"} {
			if _, ok := args[k]; ok {
				payload[k] = argInt(args, k, 0)
			}
		}
		return s.screenshot(ctx, deviceID, payload)

	case "get_device_events":
		events, err := s.db.GetEvents(deviceID, argStr(args, "event_type"), argInt(args, "limit", 20))
		if err != nil {
			return nil, err
		}
		return &toolResult{Data: events}, nil

	case "get_device_notifications":
		limit := argInt(args, "limit", 50)
		if argBool(args, "live") {
			records, err := s.collectLiveNotifications(ctx, deviceID, limit)
			if err != nil {
				return nil, err
			}
			return &toolResult{Data: records}, nil
		}
		records, err := s.db.GetNotifications(deviceID, limit)
		if err != nil {
			return nil, err
		}
		return &toolResult{Data: records}, nil

	case "get_device_sms":
		limit := argInt(args, "limit", 50)
		if argBool(args, "live") {
			messages, err := s.collectLiveSms(ctx, deviceID, limit)
			if err != nil {
				return nil, err
			}
			return &toolResult{Data: messages}, nil
		}
		messages, err := s.db.GetSmsMessages(deviceID, limit)
		if err != nil {
			return nil, err
		}
		return &toolResult{Data: messages}, nil

	case "send_device_sms":
		address, body := argStr(args, "address"), argStr(args, "body")
		if address == "" || body == "" {
			return nil, badRequest("address and body are required")
		}
		out, err := s.executeDeviceCommand(ctx, deviceID, "send_sms", map[string]any{"address": address, "body": body})
		if err != nil {
			return nil, err
		}
		return &toolResult{Data: out}, nil

	case "notification_action":
		key := argStr(args, "key")
		if key == "" {
			return nil, badRequest("key is required")
		}
		out, err := s.executeDeviceCommand(ctx, deviceID, "notification_action", map[string]any{
			"key": key, "action_index": argInt(args, "action_index", 0), "reply_text": argStr(args, "reply_text"),
		})
		if err != nil {
			return nil, err
		}
		return &toolResult{Data: out}, nil

	case "unlock_device", "lock_device", "wake_device":
		out, err := s.executeDeviceCommand(ctx, deviceID, name, map[string]any{})
		if err != nil {
			return nil, err
		}
		return &toolResult{Data: out}, nil

	case "grant_device_permission":
		pkg, perm := argStr(args, "package"), argStr(args, "permission")
		if pkg == "" || perm == "" {
			return nil, badRequest("package and permission are required")
		}
		cmdType := "revoke_permission"
		if argBool(args, "grant") {
			cmdType = "grant_permission"
		}
		out, err := s.executeDeviceCommand(ctx, deviceID, cmdType, map[string]any{"package": pkg, "permission": perm})
		if err != nil {
			return nil, err
		}
		return &toolResult{Data: out}, nil

	case "set_device_control_mode":
		mode := argStr(args, "mode")
		if mode != "auto" && mode != "consent" {
			return nil, badRequest("mode must be 'auto' or 'consent'")
		}
		out, err := s.executeDeviceCommand(ctx, deviceID, "set_control_mode", map[string]any{"mode": mode})
		if err != nil {
			return nil, err
		}
		return &toolResult{Data: out}, nil
	}
	return nil, badRequest("unknown tool %q", name)
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

// sendCommand dispatches a command to an online device and waits for the result.
func (s *Server) sendCommand(ctx context.Context, deviceID, cmdType string, payload map[string]any, timeout time.Duration) (*models.Command, error) {
	if !s.hub.EnsureOnline(deviceID, 25*time.Second) {
		return nil, &toolError{http.StatusBadGateway, fmt.Sprintf("device %s is offline", deviceID)}
	}
	cmd := &models.Command{
		ID:        uuid.New().String(),
		Actor:     auth.ActorFrom(ctx),
		DeviceID:  deviceID,
		Type:      cmdType,
		Payload:   payload,
		CreatedAt: time.Now(),
	}
	res, err := s.hub.SendCommand(cmd, timeout)
	if err != nil {
		return res, &toolError{http.StatusBadGateway, err.Error()}
	}
	return res, nil
}

func (s *Server) liveTelemetry(ctx context.Context, deviceID string) (*models.TelemetryMetric, error) {
	output, err := s.executeDeviceCommand(ctx, deviceID, "collect_telemetry", map[string]any{})
	if err != nil {
		return nil, err
	}
	var metric models.TelemetryMetric
	if err := json.Unmarshal([]byte(output), &metric); err != nil {
		return nil, fmt.Errorf("failed to parse live telemetry: %w", err)
	}
	metric.DeviceID = deviceID
	if metric.RecordedAt.IsZero() {
		metric.RecordedAt = time.Now()
	}
	_ = s.db.InsertTelemetry(&metric)
	_ = s.db.UpdateDeviceStatus(deviceID, "online")
	return &metric, nil
}

// screenshotReply is the Linux agent's JSON reply; older agents (Windows,
// Android) reply with the bare base64 image.
type screenshotReply struct {
	ImageBase64  string  `json:"image_base64"`
	MIME         string  `json:"mime"`
	Width        int     `json:"width"`
	Height       int     `json:"height"`
	ScreenWidth  int     `json:"screen_width"`
	ScreenHeight int     `json:"screen_height"`
	OffsetX      int     `json:"offset_x"`
	OffsetY      int     `json:"offset_y"`
	Scale        float64 `json:"scale"` // real pixels per image pixel
}

func (s *Server) screenshot(ctx context.Context, deviceID string, payload map[string]any) (*toolResult, error) {
	output, err := s.executeDeviceCommand(ctx, deviceID, "gui_screenshot", payload)
	if err != nil {
		return nil, err
	}
	output = strings.TrimSpace(output)
	var rep screenshotReply
	if strings.HasPrefix(output, "{") {
		if err := json.Unmarshal([]byte(output), &rep); err != nil {
			return nil, fmt.Errorf("invalid screenshot reply: %w", err)
		}
	} else {
		rep.ImageBase64 = output
	}
	img, err := base64.StdEncoding.DecodeString(rep.ImageBase64)
	if err != nil || len(img) == 0 {
		return nil, fmt.Errorf("invalid screenshot image")
	}
	mime := rep.MIME
	if mime == "" {
		mime = http.DetectContentType(img)
	}
	text := "Captura de pantalla."
	if rep.Width > 0 {
		text = fmt.Sprintf("Captura %dx%d de una pantalla real de %dx%d", rep.Width, rep.Height, rep.ScreenWidth, rep.ScreenHeight)
		if rep.OffsetX != 0 || rep.OffsetY != 0 {
			text += fmt.Sprintf(", recorte desde (%d,%d)", rep.OffsetX, rep.OffsetY)
		}
		if rep.Scale > 0 && rep.Scale != 1 {
			text += fmt.Sprintf(". Para control_gui: x_real = %d + x_imagen × %.4g, y_real = %d + y_imagen × %.4g", rep.OffsetX, rep.Scale, rep.OffsetY, rep.Scale)
		} else if rep.OffsetX != 0 || rep.OffsetY != 0 {
			text += fmt.Sprintf(". Para control_gui: x_real = %d + x_imagen, y_real = %d + y_imagen", rep.OffsetX, rep.OffsetY)
		}
		text += "."
	}
	meta := rep
	meta.ImageBase64 = ""
	return &toolResult{Data: meta, Image: img, ImageMIME: mime, Text: text}, nil
}
