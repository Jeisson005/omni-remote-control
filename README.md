# Omni Remote Control

Sistema centralizado de alto rendimiento para el control, automatización programática y recolección de telemetría continua en dispositivos cliente multiplataforma (Linux, Windows, Android, etc.).

---

## 🚀 Descripción General

**Omni Remote Control** permite orquestar flotas de dispositivos remotos mediante una arquitectura cliente-servidor basada en **Go**, **PostgreSQL** y conexiones **WebSockets bidireccionales de baja latencia**:

- **Clientes Multiplataforma**: Agentes ligeros y compilados en binarios nativos que reportan telemetría continua (hardware, estado de red, CPU, RAM, procesos, ventanas) y ejecutan órdenes remotas.
- **Control de Terminal y GUI (Linux)**: Ejecución remota de comandos shell y control total de interfaz gráfica (ratón, pulsaciones de teclado, atajos, listar y enfocar ventanas) usando herramientas estándar como `xdotool` y `wmctrl`.
- **Servidor Central (Go + PostgreSQL)**: Gestiona el ciclo de vida de los dispositivos, persistencia de métricas, despacho de órdenes y confirmaciones en tiempo real.
- **API REST y Protocolo MCP (Model Context Protocol)**: Permite que usuarios, sistemas externos y agentes de Inteligencia Artificial (LLMs) inspeccionen telemetría y comanden dispositivos de forma autónoma.

---

## 🔐 Seguridad, despliegue y dispositivos

Hay dos credenciales, ambas como `Authorization: Bearer <secreto>`:

| Credencial | Quién la usa | Para qué |
|---|---|---|
| **Llave de administrador** `OMNI_ADMIN_KEY` (`oak_…`, en `.env`) | personas, scripts y agentes de IA | API REST (`/api/v1/…`) y MCP (`/mcp`) |
| **Llave del panel** `OMNI_PANEL_KEY` (`opk_…`, en `.env`) | nginx, detrás de la contraseña del panel | lo mismo que la de administrador; sus comandos quedan como "Panel" y la pausa no la bloquea |
| **Token de dispositivo** (`odt_…`, uno por equipo) | el agente instalado en cada equipo | WebSocket `/ws/devices` y la ingesta HTTP de Android (telemetría, notificaciones, SMS) |

- Un token se **ata al primer equipo** que lo usa: no sirve para hacerse pasar por otro, y el servidor siempre toma el `device_id` de la conexión, no del mensaje. Revocarlo desconecta el equipo al instante.
- En la base solo se guarda el SHA-256 de cada token. Sin credenciales solo responde `/health`.
- Las capturas no se guardan en la base (solo un resumen en el historial de comandos).
- El control es **desatendido**: no pide aprobación, pero en Linux y Windows aparece un aviso rojo "CONTROL REMOTO ACTIVO (IA)" siempre encima, con lo que se está haciendo, mientras haya comandos (se oculta 15 s después del último).
- Los agentes de Linux y Windows corren **como el usuario de la sesión** (no root/SYSTEM): la terminal tiene sus permisos y la GUI funciona en su escritorio.

### Panel web (`https://omni.<dominio>`)

Para supervisar a las IAs, protegido con la contraseña compartida de nginx (`nginx/auth/.htpasswd`); nginx agrega la llave del panel por detrás, así que nunca llega al navegador.

Código en `server/web/`: **Angular 22 + Taiga UI 5** (Apache-2.0, tema oscuro), el mismo stack y la misma base (`src/app/kit/`, `src/styles.less`) que los demás paneles propios (MCP Gateway, Steel, Headscale). El Dockerfile compila el panel con Node y lo incluye en el binario de Go (`go:embed`); rutas con hash (`#/actividad`) porque el servidor solo sirve archivos. Fuentes del sistema (sin Google Fonts) para que funcione con la CSP estricta.

```bash
cd server/web && npm ci && npx ng build     # -> dist/browser (lo que embebe web.go)
npx ng serve --proxy-config ...             # desarrollo, con un proxy que agregue la llave del panel
```

- **Equipos:** en línea o no, CPU, RAM, batería, red, IP pública; ver la pantalla en vivo, telemetría en vivo y eventos.
- **Actividad:** historial de todo lo que se ejecutó (hora, equipo, origen IA/API/Panel, acción, estado, duración, parámetros y salida), con filtros y búsqueda.
- **Pausa:** general o por equipo. Mientras está activa, el servidor rechaza los comandos de los agentes de IA y de la API (quedan en el historial como *bloqueado*); el panel conserva el control.
- **Llaves:** crear la de un equipo nuevo (se muestra una vez) y revocarlas.

Las escrituras del panel exigen la cabecera `X-Panel: 1` (protección CSRF: la contraseña Basic la envía el navegador sola). vhost: `location /` y `location /api/` hacia el servidor con `auth_basic` e `include /etc/nginx/auth/omni_panel.secret;` (generado con `scripts/panel_nginx_key.sh`), sin publicar `/mcp` ni `/ws/devices`.

### Servidor (VPS)

```bash
./scripts/install_server.sh        # .env con secretos aleatorios, build, arranque, health
./scripts/enroll.sh laptop         # token para un equipo nuevo (se muestra una sola vez)
./scripts/enroll.sh --list         # tokens y a qué equipo quedó atado cada uno
./scripts/enroll.sh --revoke <id>  # revoca y desconecta
```

- Escucha solo en `127.0.0.1:8097`; nginx lo publica como `https://orc.<dominio>` con `location ~ ^/(ws/devices|api/|mcp)` (WebSocket + streaming, `proxy_read_timeout 900s`, `proxy_buffering off`, límite de peticiones) y `location / { return 404; }`.
- Base de datos: la base `omni` (con su propio rol) dentro del Postgres compartido de `vps-tools/postgres`, vía PgBouncer (`vps-pgbouncer:5432` en la red `postgres-apps`). `install_server.sh` la crea con `create_app_db.sh` (idempotente); ese stack tiene que estar arriba antes. `vps-tools/backup` la respalda cada noche junto con las demás bases.
- Retención: la telemetría horaria se guarda `OMNI_RETENTION_TELEMETRY_DAYS` días (90) y comandos, eventos, notificaciones y SMS `OMNI_RETENTION_HISTORY_DAYS` (180); el servidor purga al arrancar y cada 24 h (0 = guardar para siempre). Los equipos, sus tokens y su ficha nunca se purgan.

### Conectar un agente de IA (MCP)

MCP Streamable HTTP en `https://orc.<dominio>/mcp` (en el servidor: `http://127.0.0.1:8097/mcp`), cabecera `Authorization: Bearer <OMNI_ADMIN_KEY>`. Herramientas: `list_devices`, `execute_shell_command`, `control_gui`, `get_device_screenshot` (devuelve la imagen; reducida a 1600 px de ancho por defecto, con recorte opcional y el factor para convertir coordenadas), `get_device_telemetry`, `get_device_events` y las de Android. El servidor envía instrucciones de uso (capturar antes de hacer clic, no hacer acciones destructivas sin pedido, etc.).

```bash
claude mcp add --transport http --scope user omni https://orc.jeisson.top/mcp --header "Authorization: Bearer $OMNI_ADMIN_KEY"
```

---

## 📊 Estrategia de Telemetría

Para garantizar un monitoreo integral sin saturar la red ni la base de datos, la telemetría se divide en dos niveles:

1. **Telemetría Inicial / Estática (Registro y Heartbeat Diario):**
   - Hostname, distribución Linux (`/etc/os-release`), versión del kernel, arquitectura.
   - Modelo de CPU y cantidad de núcleos (`/proc/cpuinfo`).
   - Memoria RAM total y espacio en disco.
   - Dirección IP local, dirección MAC y zona horaria.
   - Versión del agente.
   
2. **Telemetría Dinámica Periódica (Intervalo por defecto: 1 hora / 3600s, configurable):**
   - Porcentaje de uso de CPU (cálculo delta en tiempo real).
   - Memoria RAM utilizada (MB y porcentaje de ocupación).
   - Porcentaje de uso del disco principal.
   - **Nivel de batería (`battery_pct`)** y estado de carga (`is_charging`).
   - **Nombre de la red actual (`network_name`)**: SSID Wi-Fi (ej. "MiOficina-5G") o interfaz activa (ej. "eth0", "Wi-Fi").
   - **Dirección IP pública (`public_ip`)**: Resolución remota con caché local de 15 minutos.
   - **Tiempo de actividad (`uptime_seconds`)**: Segundos de encendido del sistema operativo.
   - Lista de ventanas activas/visibles con sus IDs y títulos (`wmctrl -l` en Linux, `EnumWindows` en Windows).
   - Top procesos del sistema ordenados por consumo de CPU y memoria (`ps` en Linux, `tasklist` en Windows).

3. **Telemetría en Vivo a Demanda (On-Demand Live Collection):**
   - Permite solicitar en cualquier momento el estado actual del dispositivo en tiempo real.
   - El servidor solicita al agente cliente vía WebSocket que recopile las métricas en ese instante exacto.
   - El resultado se **persiste automáticamente en PostgreSQL** en la tabla `telemetry_metrics` y se **entrega de inmediato en la respuesta HTTP o del MCP tool**.

4. **Eventos de Telemetría y Ciclo de Vida (`device_events`):**
   - `client_started`: Emitido al iniciar el software o encender el agente cliente, reportando uptime, red y versión.
   - `client_stopping`: Emitido al apagar o reiniciar el equipo de forma limpia (capturando `SIGINT`, `SIGTERM` o cierre de servicio).
   - `network_connected` / `network_disconnected`: Reporta desconexiones y recuperaciones de red local y servidor.
   - `network_changed`: Reporta variaciones de red activa (cambio de SSID Wi-Fi o cambio de interfaz/IP).
   - `battery_low`: Emite advertencia cuando la batería cae al 20% o menos en modo descarga.

---

## 📐 Arquitectura del Sistema

```
  ┌─────────────────────────────────────────────────────────────┐
  │                 Dispositivos Clientes                       │
  │  (Linux: omni-agent con xdotool / wmctrl / procps / sysinfo) │
  └──────────────────────────────┬──────────────────────────────┘
                                 │
                                 │ WebSocket Bidireccional (/ws/devices)
                                 ▼
                 ┌───────────────────────────────┐
                 │       Servidor Central        │
                 │          (Golang)             │
                 │   - Hub de Conexiones WS      │
                 │   - Despachador de Comandos   │
                 │   - Ingesta de Telemetría     │
                 └───────┬──────────────┬────────┘
                         │              │
        SQL Queries &    │              │ HTTP REST & MCP Tools
        Persistencia     │              │
                         ▼              ▼
                 ┌──────────────┐   ┌─────────────────────────────┐
                 │  PostgreSQL  │   │     API REST & MCP Tools    │
                 │  (16-alpine) │   │   - GET /api/v1/devices     │
                 └──────────────┘   │   - POST /commands          │
                                    │   - POST /mcp/tools/call    │
                                    └─────────────────────────────┘
```

---

## 📂 Estructura del Repositorio

```text
omni-remote-control/
├── client-linux/                  # Agente para Linux (X11 / Headless)
│   ├── cmd/agent/main.go          # Punto de entrada del agente Linux
│   ├── internal/
│   │   ├── config/                # Configuración y persistencia de Device ID
│   │   ├── sysinfo/               # Telemetría estática (CPU, RAM, kernel, red)
│   │   ├── metrics/               # Telemetría dinámica (CPU%, RAM%, ventanas, procesos)
│   │   ├── executor/              # Ejecutor seguro de comandos shell
│   │   ├── gui/                   # Controlador GUI (xdotool y wmctrl)
│   │   └── connection/            # Cliente WebSocket y reconexión automática
│   ├── install.sh                 # Instalador idempotente (Debian, Ubuntu, Fedora, Arch)
│   ├── Dockerfile.test            # Entorno de pruebas con Xvfb, Openbox y xterm
│   └── entrypoint-test.sh         # Script de inicio para entorno X11 virtual
│
├── client-windows/                # Agente para Windows (Win32 nativo)
│   ├── cmd/agent/main.go          # Punto de entrada del agente Windows
│   ├── internal/
│   │   ├── config/                # Configuración y persistencia en ProgramData
│   │   ├── sysinfo/               # Telemetría estática vía Win32 API
│   │   ├── metrics/               # Telemetría dinámica (GetSystemTimes, EnumWindows, tasklist)
│   │   ├── executor/              # Ejecución de PowerShell y cmd.exe
│   │   ├── win32/                 # Wrappers nativos de user32.dll y kernel32.dll (sin CGO)
│   │   ├── gui/                   # Control GUI (cursor, clics, unicode typing, ventanas)
│   │   └── connection/            # Conexión WebSocket al servidor
│   └── install.ps1                # Instalador idempotente en PowerShell (Scheduled Task)
│
├── server/
│   ├── cmd/server/main.go             # Punto de entrada del servidor Go
│   ├── internal/
│   │   ├── api/                       # Endpoints REST y herramientas MCP
│   │   ├── ws/                        # Hub WebSocket concurrente
│   │   ├── db/                        # Conexión y migraciones automáticas PostgreSQL
│   │   └── models/                    # Modelos de dominio y contratos
│   └── Dockerfile                     # Imagen de producción ligera multi-etapa
│
├── docker-compose.yml                 # Despliegue de Server + PostgreSQL + Cliente Linux de prueba
└── README.md
```

---

## 🚀 Prueba local con Docker

```bash
./scripts/install_server.sh                         # servidor (necesita vps-tools/postgres arriba y la red de nginx: NGINX_NETWORK)
OMNI_TEST_TOKEN=$(./scripts/enroll.sh xvfb | awk '/^token:/{print $2}') \
  docker compose --profile test up -d --build client-linux   # agente en un escritorio virtual (Xvfb)
```

---

## 🌐 Endpoints de la API REST

Todas las llamadas llevan la llave de administrador:

```bash
OMNI=https://orc.jeisson.top   # o http://127.0.0.1:8097 en el servidor
AUTH="Authorization: Bearer $OMNI_ADMIN_KEY"
```

### 1. Listar Dispositivos Registrados
```bash
curl -s -H "$AUTH" $OMNI/api/v1/devices | python3 -m json.tool
```

### 2. Consultar Telemetría de un Dispositivo

* **Historial almacenado en Base de Datos:**
```bash
curl -s -H "$AUTH" "$OMNI/api/v1/devices/<DEVICE_ID>/telemetry?limit=5" | python3 -m json.tool
```

* **Telemetría EN VIVO a demanda (recolectada al instante y guardada en BD):**
```bash
# Vía parámetro ?live=true
curl -s -H "$AUTH" "$OMNI/api/v1/devices/<DEVICE_ID>/telemetry?live=true" | python3 -m json.tool

# O directamente vía subruta /telemetry/live
curl -s -H "$AUTH" "$OMNI/api/v1/devices/<DEVICE_ID>/telemetry/live" | python3 -m json.tool
```

### 3. Consultar Eventos de Telemetría y Ciclo de Vida
```bash
# Listar últimos eventos (arranque, apagado, red, batería)
curl -s -H "$AUTH" "$OMNI/api/v1/devices/<DEVICE_ID>/events" | python3 -m json.tool

# Filtrar por tipo de evento
curl -s -H "$AUTH" "$OMNI/api/v1/devices/<DEVICE_ID>/events?type=client_started" | python3 -m json.tool
```

### 4. Ingesta Directa de Telemetría vía HTTP (Android WorkManager)
```bash
curl -s -X POST -H "$AUTH" $OMNI/api/v1/telemetry \
  -H "Content-Type: application/json" \
  -d '{
    "device_id": "android-mi-dispositivo",
    "cpu_usage_pct": 10.2,
    "ram_usage_pct": 45.0,
    "ram_used_bytes": 1800000000,
    "disk_usage_pct": 32.5,
    "battery_pct": 85.0,
    "is_charging": false,
    "network_name": "Wi-Fi (Oficina-5G)",
    "public_ip": "186.144.41.3",
    "uptime_seconds": 36000
  }' | python3 -m json.tool
```

### 5. Ejecutar Comando en Terminal Remota
```bash
curl -s -X POST -H "$AUTH" "$OMNI/api/v1/devices/<DEVICE_ID>/commands" \
  -H "Content-Type: application/json" \
  -d '{
    "type": "shell",
    "payload": {
      "command": "uname -a && uptime"
    }
  }' | python3 -m json.tool
```

### 6. Control de GUI Remota (Ratón, Teclado y Ventanas)

* **Listar ventanas visibles:**
```bash
curl -s -X POST -H "$AUTH" "$OMNI/api/v1/devices/<DEVICE_ID>/commands" \
  -H "Content-Type: application/json" \
  -d '{
    "type": "gui_window",
    "payload": { "sub_action": "list" }
  }' | python3 -m json.tool
```

* **Mover cursor y hacer clic:**
```bash
curl -s -X POST -H "$AUTH" "$OMNI/api/v1/devices/<DEVICE_ID>/commands" \
  -H "Content-Type: application/json" \
  -d '{
    "type": "gui_click",
    "payload": { "x": 400, "y": 300, "button": 1 }
  }' | python3 -m json.tool
```

* **Tipear texto en la ventana activa:**
```bash
curl -s -X POST -H "$AUTH" "$OMNI/api/v1/devices/<DEVICE_ID>/commands" \
  -H "Content-Type: application/json" \
  -d '{
    "type": "gui_type",
    "payload": { "text": "ls -la\n" }
  }' | python3 -m json.tool
```

### 7. Captura de Pantalla a Demanda (Screenshots)

Obtén una captura en tiempo real de la pantalla del cliente (Linux, Windows o Android) directamente como imagen PNG:

* **Descargar o ver imagen PNG directamente:**
```bash
curl -s -H "$AUTH" "$OMNI/api/v1/devices/<DEVICE_ID>/screenshot" -o pantalla.png
```

* **Vía comando genérico (retorna base64):**
```bash
curl -s -X POST -H "$AUTH" "$OMNI/api/v1/devices/<DEVICE_ID>/commands" \
  -H "Content-Type: application/json" \
  -d '{ "type": "gui_screenshot" }' | python3 -m json.tool
```

### 8. Notificaciones de Android (NotificationListenerService)

Consulta las notificaciones capturadas de otras apps (WhatsApp, correo, bancos, etc.):

```bash
# Historial almacenado en base de datos
curl -s -H "$AUTH" "$OMNI/api/v1/devices/<DEVICE_ID>/notifications?limit=50" | python3 -m json.tool

# Lectura EN VIVO (despierta el dispositivo vía FCM y lee las notificaciones activas)
curl -s -H "$AUTH" "$OMNI/api/v1/devices/<DEVICE_ID>/notifications/live" | python3 -m json.tool
```

Ejecutar un botón de acción de una notificación (por ejemplo "Responder" o "Marcar como leído"):

```bash
curl -s -X POST -H "$AUTH" "$OMNI/api/v1/devices/<DEVICE_ID>/notifications/action" \
  -H "Content-Type: application/json" \
  -d '{
    "key": "<NOTIFICATION_KEY (campo external_id)>",
    "action_index": 0,
    "reply_text": "Respuesta opcional para RemoteInput"
  }' | python3 -m json.tool
```

### 9. SMS de Android (interceptor + historial + envío)

```bash
# SMS entrantes reenviados por el BroadcastReceiver (historial en BD)
curl -s -H "$AUTH" "$OMNI/api/v1/devices/<DEVICE_ID>/sms?limit=50" | python3 -m json.tool

# Lectura EN VIVO de la bandeja de entrada (READ_SMS, despierta vía FCM)
curl -s -H "$AUTH" "$OMNI/api/v1/devices/<DEVICE_ID>/sms/live" | python3 -m json.tool

# Enviar un SMS desde el dispositivo remoto (SEND_SMS)
curl -s -X POST -H "$AUTH" "$OMNI/api/v1/devices/<DEVICE_ID>/sms" \
  -H "Content-Type: application/json" \
  -d '{ "address": "+573001234567", "body": "Hola desde Omni Remote" }' | python3 -m json.tool
```

### 10. Ingesta directa de notificaciones y SMS (Doze-friendly)

Los clientes Android reenvían automáticamente los eventos capturados aunque no haya sesión WebSocket activa:

```bash
curl -s -X POST -H "$AUTH" $OMNI/api/v1/notifications \
  -H "Content-Type: application/json" \
  -d '{
    "device_id": "android-mi-dispositivo",
    "external_id": "0|com.whatsapp|1234|null|10123",
    "package_name": "com.whatsapp",
    "app_name": "WhatsApp",
    "title": "Contacto",
    "text": "Hola, ¿cómo estás?",
    "posted_at": "2026-09-16T12:00:00.000Z",
    "received_at": "2026-09-16T12:00:01.000Z"
  }' | python3 -m json.tool

curl -s -X POST -H "$AUTH" $OMNI/api/v1/sms \
  -H "Content-Type: application/json" \
  -d '{
    "device_id": "android-mi-dispositivo",
    "external_id": "sms-+573001234567-1758024000000-12345",
    "direction": "inbound",
    "address": "+573001234567",
    "body": "Mensaje recibido",
    "timestamp": "2026-09-16T12:00:00.000Z",
    "received_at": "2026-09-16T12:00:01.000Z"
  }' | python3 -m json.tool
```

### 11. Modo de Control y Desbloqueo (Android)

```bash
# Consultar el estado de bloqueo/capacidades de un dispositivo
curl -s -X POST -H "$AUTH" "$OMNI/api/v1/devices/<DEVICE_ID>/commands" \
  -H "Content-Type: application/json" \
  -d '{ "type": "get_lock_state" }' | python3 -m json.tool

# Despertar / desbloquear / bloquear la pantalla
curl -s -X POST -H "$AUTH" "$OMNI/api/v1/devices/<DEVICE_ID>/wake"
curl -s -X POST -H "$AUTH" "$OMNI/api/v1/devices/<DEVICE_ID>/unlock"
curl -s -X POST -H "$AUTH" "$OMNI/api/v1/devices/<DEVICE_ID>/lock"

# Cambiar el modo de control (auto/consent) — requiere allow_remote_mode_change en el dispositivo
curl -s -X POST -H "$AUTH" "$OMNI/api/v1/devices/<DEVICE_ID>/mode" \
  -H "Content-Type: application/json" -d '{ "mode": "auto" }'

# Conceder/revocar un permiso peligroso de forma silenciosa vía Shizuku
curl -s -X POST -H "$AUTH" "$OMNI/api/v1/devices/<DEVICE_ID>/permissions" \
  -H "Content-Type: application/json" \
  -d '{ "package": "com.example.app", "permission": "android.permission.CAMERA", "grant": true }'

# Registrar token FCM desde el dispositivo (lo hace el agente automáticamente)
curl -s -X POST -H "$AUTH" "$OMNI/api/v1/devices/<DEVICE_ID>/fcm-token" \
  -H "Content-Type: application/json" -d '{ "token": "<FCM_TOKEN>" }'
```

#### Modos de control

- **`consent` (por defecto):** toda toma de control remota muestra una notificación con **Permitir / Denegar**. El dispositivo no abre sesión hasta que el usuario acepta.
- **`auto`:** control totalmente desatendido (opt-in explícito en la app, con advertencia).

#### Estrategias de desbloqueo (Android)

| Estrategia | Cómo funciona | Requisitos | Guarda credencial |
|---|---|---|---|
| **Device Owner** | `setKeyguardDisabled(true)` | App provisionada como Device Owner (`adb shell dpm set-device-owner`) | No |
| **Shizuku keyguard** | `locksettings set-disabled true` | Shizuku activo con shell/root | No |
| **Patrón local** | Reproduce el patrón con `input swipe` | Shizuku activo | Sí (cifrado, solo local) |
| **Ninguna** | Despierta y descarta keyguard no seguro | — | No |

> **Seguridad:** el PIN/patrón se guarda **solo en el dispositivo** con `EncryptedSharedPreferences` (Android Keystore), nunca se envía al servidor ni se registra en logs. El desbloqueo por `input` de un keyguard seguro es **best-effort** y depende del OEM/versión y de la calibración de coordenadas del patrón.

---

## 🤖 Integración con Model Context Protocol (MCP)

El servidor es un servidor MCP real (Streamable HTTP, SDK oficial de Go) en `/mcp`; ver *Conectar un agente de IA* arriba. Para scripts sin cliente MCP siguen las mismas herramientas por REST:

```bash
curl -s -H "$AUTH" $OMNI/api/v1/mcp/tools | python3 -m json.tool
curl -s -X POST -H "$AUTH" $OMNI/api/v1/mcp/tools/call -H "Content-Type: application/json" \
  -d '{"name": "execute_shell_command", "arguments": {"device_id": "<DEVICE_ID>", "command": "free -h"}}'
```

---

## 📦 Instalación del Agente en Linux

Se instala para el **usuario de escritorio** (servicio `systemd --user`), sin root:

```bash
OMNI_TOKEN=odt_... ./client-linux/install.sh      # token de scripts/enroll.sh
journalctl --user -u omni-agent -f                 # logs
```

El instalador guarda la configuración en `~/.config/omni-agent/config.env` (permisos 600), compila el binario (con Go o, si no hay, con Docker) en `~/.local/bin/omni-agent` y crea el servicio de usuario. Requiere X11; para la GUI necesita `xdotool` y `wmctrl` (las capturas se toman directamente del servidor X). La terminal usa `bash -lc` en `$HOME`, con el PATH del perfil del usuario. Corre mientras la sesión está abierta; para que la terminal responda también tras reiniciar sin iniciar sesión: `sudo loginctl enable-linger $USER`.

---

## 🪟 Instalación del Agente en Windows (Idempotente)

El agente de Windows está desarrollado en Go utilizando llamadas nativas a la API Win32 (`user32.dll` y `kernel32.dll`), por lo que **no requiere dependencias CGO ni runtimes externos**.

### 1. Compilación Cruzada (desde Linux / CI/CD):
```bash
cd client-windows
GOOS=windows GOARCH=amd64 go build -ldflags="-w -s" -o omni-agent.exe cmd/agent/main.go
```

### 2. Instalación con PowerShell (como el usuario, sin administrador):
```powershell
.\client-windows\install.ps1 -Token odt_...
```

El instalador en PowerShell:
1. Usa `%LOCALAPPDATA%\OmniAgent` (binario, `config.env` con la llave legible solo por el usuario, `device-id`).
2. Genera y guarda un `device-id` único a partir del UUID de la BIOS/Motherboard.
3. Copia el binario `omni-agent.exe`.
4. Registra e inicia una Tarea Programada que corre al iniciar sesión, en la sesión del usuario y con sus permisos (necesario para controlar su escritorio).

---

## 📱 Cliente Android (Kotlin / Doze-Friendly)

Ubicado en `client-android/`, desarrollado en **Kotlin nativo** con un enfoque de ultra bajo consumo de batería y sin conexión persistente obligatoria:

1. **Telemetría Pasiva con `WorkManager`**:
   - Tarea periódica cada 15 a 30 minutos restringida por `setRequiresBatteryNotLow(true)`.
   - Recolecta nivel de batería, estado de carga, consumo de RAM, ocupación de almacenamiento, nombre/SSID de la red, IP pública y tiempo de actividad (uptime).
   - Entrega los datos mediante HTTP POST a `/api/v1/telemetry` respetando los ciclos profundos de reposo del sistema (**Doze mode**).

2. **Despertador Remoto con Firebase Cloud Messaging (`FCM`)**:
   - El dispositivo duerme sin conexiones abiertas de WebSocket ni consumo activo de CPU.
   - Al requerirse control en vivo, el backend envía un push FCM de alta prioridad (`action: "START_CONTROL"`).
   - El servicio adquiere un `WakeLock` temporal para encender la pantalla si está apagada y abre la sesión WebSocket.

3. **Control y Ejecución con `AccessibilityService`**:
   - **Clics y Toques**: Ejecución precisa con `dispatchGesture`.
   - **Deslizamientos (`swipe`)**: Gesto continuo con coordenadas de inicio, fin y duración.
   - **Entrada de Texto**: Inyección mediante `ACTION_SET_TEXT` en el nodo de entrada activo o especificado.
   - **Acciones Globales**: Navegación de sistema (`Back`, `Home`, `Recents`, `Notifications`).
   - **Inspección de Pantalla (`get_tree`)**: Extrae el árbol jerárquico de nodos UI visibles para automatizaciones de IA.

4. **Watchdog de Inactividad (60 Segundos)**:
   - Si no se reciben órdenes durante 60 segundos (o si se envía `action: "STOP"`), la sesión WebSocket se desconecta, se libera el `WakeLock` y el dispositivo vuelve al modo Doze.

5. **Lectura de Notificaciones con `NotificationListenerService`**:
   - Captura en tiempo real título, texto completo, subtexto, paquete, app, categoría y botones de acción de **cualquier** aplicación.
   - Expone las notificaciones activas bajo demanda (comando `get_notifications`) y permite ejecutar botones de acción (`notification_action`), incluidas respuestas por `RemoteInput`.
   - Requiere el permiso manual **Ajustes > Notificaciones > Acceso a notificaciones** (se solicita desde la app con el botón "Habilitar").

6. **Interceptor y Gestión de SMS**:
   - `BroadcastReceiver` (`SmsReceiver`) intercepta los SMS entrantes vía `RECEIVE_SMS` en el momento exacto en que llegan al módem, combinando mensajes multiparte y reenviándolos al servidor.
   - Historial completo de la bandeja de entrada vía `READ_SMS` (`content://sms/inbox`, comando `get_sms`).
   - Envío de SMS vía `SEND_SMS` (comando `send_sms`).
   - Requiere permisos de runtime, solicitados desde la app con el botón "Solicitar".

7. **Reenvío Robusto (Doze-friendly) y Despertador FCM**:
   - Cada notificación/SMS se persiste en una cola local (`omni_pending_sync.json`) y se intenta entregar de inmediato por HTTP POST.
   - Lo que no se logra entregar se vacía al abrir sesión WebSocket o al ejecutarse el worker de telemetría.
   - El servidor usa **FCM (HTTP v1)** para despertar al dispositivo y abrir una sesión cuando se solicita lectura en vivo.

### Configuración de FCM en el servidor (opcional)

Para habilitar el despertador remoto, exporta las credenciales de una cuenta de servicio de Firebase antes de iniciar el servidor:

```bash
export FCM_CREDENTIALS_JSON="/ruta/a/service-account.json"  # o el JSON embebido como string
export FCM_PROJECT_ID="mi-proyecto-firebase"
```

Si FCM no está configurado, el servidor sigue funcionando: las lecturas "live" solo funcionarán si el dispositivo ya tiene una sesión abierta.

> Nota: para que el cliente Android reciba los push FCM debes colocar tu `google-services.json` en `client-android/app/` y aplicar el plugin `com.google.gms.google-services` en `client-android/app/build.gradle.kts`.

### Conexión al servidor

En la app: URL `https://orc.jeisson.top` y el **token del dispositivo** (de `scripts/enroll.sh`), botón *Guardar*. El token se guarda cifrado con Android Keystore y viaja en el WebSocket y en cada envío HTTP.

### Compilación y Despliegue de Android:
```bash
cd client-android
gradle assembleDebug      # Gradle 8.7+ y Android SDK 34 (sdk.dir en local.properties)
adb install -r app/build/outputs/apk/debug/app-debug.apk
```
