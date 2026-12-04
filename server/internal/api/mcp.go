package api

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/Jeisson005/omni-remote-control/server/internal/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const mcpInstructions = `Controla los equipos de Jeisson que tienen el agente omni instalado (laptop Linux; también Windows y su celular Android si están registrados).
- Empieza con list_devices para obtener el device_id y ver qué está online.
- El control es desatendido: no pide aprobación, pero el equipo muestra un aviso visible mientras se usa. Actúa solo sobre lo que te pidieron.
- Prefiere execute_shell_command cuando la tarea se pueda hacer por terminal; usa la GUI para lo que solo se hace con ventanas.
- ESTRUCTURA PRIMERO, capturas después: para ver y actuar sobre una interfaz usa control_gui action=tree (árbol de accesibilidad con roles, nombres, límites y acciones) y luego click_element / type_element / focus_element por nombre, rol o id del elemento. Solo si el árbol no está disponible (el servicio de accesibilidad apagado, una app que no lo expone, un juego o un lienzo) pasa a capturas: get_device_screenshot, y clic/teclado por coordenadas, verificando con otra captura.
- En Android, tree devuelve el árbol de accesibilidad del teléfono; los toques se hacen con control_gui click usando el centro de los límites que trae el árbol (sin captura).
- Navegador real del equipo: si la tarjeta muestra 'navegador' disponible, usa la herramienta browser (status, tabs, execute) para trabajar en el Chrome del equipo con las sesiones abiertas; también estructura (DOM/selectores) primero. Steel sigue siendo para navegadores aislados.
- Si una herramienta responde que el control está en pausa, no reintentes ni busques otra vía: avísale a Jeisson (él lo reanuda desde el panel omni).
- Todo lo que hagas queda registrado en el historial del panel.
- No envíes SMS, no respondas notificaciones, no borres archivos, no cierres ventanas con trabajo sin guardar ni ejecutes comandos destructivos o con sudo si Jeisson no lo pidió.`

// mcpHandler serves the tools over MCP Streamable HTTP (stateless: every
// request stands alone, so server restarts never break a client's session).
func (s *Server) mcpHandler() http.Handler {
	server := mcp.NewServer(&mcp.Implementation{Name: "omni-remote-control", Version: Version},
		&mcp.ServerOptions{Instructions: mcpInstructions})
	for _, t := range toolDefs {
		t := t
		server.AddTool(&mcp.Tool{Name: t.Name, Description: t.Description, InputSchema: t.schema()},
			func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				args := map[string]any{}
				if len(req.Params.Arguments) > 0 {
					if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
						return errorResult("invalid arguments: " + err.Error()), nil
					}
				}
				res, err := s.runTool(auth.WithActor(ctx, auth.ActorMCP), t.Name, args)
				if err != nil {
					return errorResult(err.Error()), nil
				}
				out := &mcp.CallToolResult{}
				if res.Image != nil {
					out.Content = append(out.Content, &mcp.TextContent{Text: res.Text},
						&mcp.ImageContent{Data: res.Image, MIMEType: res.ImageMIME})
					return out, nil
				}
				data, _ := json.MarshalIndent(res.Data, "", "  ")
				out.Content = append(out.Content, &mcp.TextContent{Text: string(data)})
				return out, nil
			})
	}
	return mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: true, StreamKeepAlive: 20 * time.Second})
}

func errorResult(msg string) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: msg}}}
}
