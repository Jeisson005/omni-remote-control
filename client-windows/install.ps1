# ==============================================================================
# Omni Remote Control - Instalador Idempotente para Agente Windows (PowerShell)
# Se instala para el USUARIO actual (sin administrador): la tarea programada
# corre en su sesion al iniciar sesion, con acceso a su escritorio (GUI y
# capturas) y con sus permisos. Configuracion y llave en %LOCALAPPDATA%\OmniAgent.
#
#   .\install.ps1 -Token odt_...     (token de scripts/enroll.sh en el servidor)
# ==============================================================================

param (
    [string]$Token = "",
    [string]$ServerUrl = "wss://omni.jeisson.top/ws/devices",
    [string]$DeviceName = $env:COMPUTERNAME,
    [string]$InstallDir = "$env:LOCALAPPDATA\OmniAgent",
    [string]$DataDir = "$env:LOCALAPPDATA\OmniAgent"
)

$ErrorActionPreference = "Stop"

Write-Host "======================================================" -ForegroundColor Cyan
Write-Host "  Omni Remote Control Agent - Instalador para Windows" -ForegroundColor Cyan
Write-Host "======================================================" -ForegroundColor Cyan

# 1. Crear directorios de instalación y datos
Write-Host "[INFO] Verificando directorios..." -ForegroundColor Blue
if (-not (Test-Path $InstallDir)) {
    New-Item -Path $InstallDir -ItemType Directory -Force | Out-Null
    Write-Host "[OK] Directorio de instalacion creado: $InstallDir" -ForegroundColor Green
} else {
    Write-Host "[OK] Directorio de instalacion existente: $InstallDir" -ForegroundColor Green
}

if (-not (Test-Path $DataDir)) {
    New-Item -Path $DataDir -ItemType Directory -Force | Out-Null
    Write-Host "[OK] Directorio de datos creado: $DataDir" -ForegroundColor Green
} else {
    Write-Host "[OK] Directorio de datos existente: $DataDir" -ForegroundColor Green
}

# 2. Generar y persistir Device ID único e inmutable
$DeviceIdFile = Join-Path $DataDir "device-id"
if (-not (Test-Path $DeviceIdFile)) {
    # Intentar obtener UUID de BIOS / Motherboard
    $Csprod = Get-CimInstance -ClassName Win32_ComputerSystemProduct -ErrorAction SilentlyContinue
    if ($Csprod -and $Csprod.UUID) {
        $RawId = ($Csprod.UUID -replace '-', '').ToLower().Substring(0, 32)
        $DeviceId = "windows-$RawId"
    } else {
        $DeviceId = "windows-" + [System.Guid]::NewGuid().ToString("N")
    }
    Set-Content -Path $DeviceIdFile -Value $DeviceId -NoNewline
    Write-Host "[OK] Nuevo Device ID generado: $DeviceId" -ForegroundColor Green
} else {
    $DeviceId = (Get-Content -Path $DeviceIdFile -Raw).Trim()
    Write-Host "[OK] Device ID existente detectado: $DeviceId" -ForegroundColor Green
}

# 3. Archivo de configuracion (se reescribe; la llave anterior se conserva si no se pasa -Token)
$ConfigFile = Join-Path $DataDir "config.env"
if (-not $Token -and (Test-Path $ConfigFile)) {
    $line = Get-Content $ConfigFile | Where-Object { $_ -match '^OMNI_TOKEN=' } | Select-Object -Last 1
    if ($line) { $Token = $line.Substring(11).Trim() }
}
if (-not $Token) { throw "Falta -Token (crealo en el servidor con scripts/enroll.sh <nombre>)" }
$ConfigContent = @"
OMNI_SERVER_URL=$ServerUrl
OMNI_TOKEN=$Token
OMNI_DEVICE_NAME=$DeviceName
OMNI_DEVICE_ID=$DeviceId
OMNI_METRICS_SECONDS=3600
OMNI_HEARTBEAT_SECONDS=86400
"@
Set-Content -Path $ConfigFile -Value $ConfigContent -Encoding ASCII
# Solo el usuario actual puede leer la llave
icacls $ConfigFile /inheritance:r /grant:r "$($env:USERNAME):(R,W)" | Out-Null
Write-Host "[OK] Configuracion en: $ConfigFile" -ForegroundColor Green

# 4. Copiar o compilar el binario (detener la version anterior: el .exe en uso esta bloqueado)
if (Get-ScheduledTask -TaskName "OmniAgentService" -ErrorAction SilentlyContinue) {
    Stop-ScheduledTask -TaskName "OmniAgentService" -ErrorAction SilentlyContinue
}
Get-Process -Name "omni-agent" -ErrorAction SilentlyContinue | Stop-Process -Force -ErrorAction SilentlyContinue

$CurrentDir = Split-Path -Parent $MyInvocation.MyCommand.Definition
$SourceBinary = Join-Path $CurrentDir "omni-agent.exe"
$DestBinary = Join-Path $InstallDir "omni-agent.exe"

if (Test-Path $SourceBinary) {
    Copy-Item -Path $SourceBinary -Destination $DestBinary -Force
    Write-Host "[OK] Binario copiado exitosamente a $DestBinary" -ForegroundColor Green
} elseif (Get-Command go -ErrorAction SilentlyContinue) {
    Write-Host "[INFO] Compilando binario con Go..." -ForegroundColor Blue
    Push-Location $CurrentDir
    go build -ldflags="-w -s" -o $DestBinary cmd/agent/main.go
    Pop-Location
    Write-Host "[OK] Compilacion exitosa en $DestBinary" -ForegroundColor Green
} else {
    if (-not (Test-Path $DestBinary)) {
        Write-Warning "No se encontro omni-agent.exe ni el compilador Go. Por favor copie omni-agent.exe en $InstallDir"
    } else {
        Write-Host "[OK] Binario existente mantenido en $DestBinary" -ForegroundColor Green
    }
}

# 5. Configurar Tarea Programada de Inicio Automático (Scheduled Task)
$TaskName = "OmniAgentService"
Write-Host "[INFO] Configurando ejecucion automatica en el sistema..." -ForegroundColor Blue

$Action = New-ScheduledTaskAction -Execute $DestBinary
$Trigger = New-ScheduledTaskTrigger -AtLogOn -User "$env:USERDOMAIN\$env:USERNAME"
$Principal = New-ScheduledTaskPrincipal -UserId "$env:USERDOMAIN\$env:USERNAME" -LogonType Interactive -RunLevel Limited
$Settings = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -RestartCount 999 -RestartInterval (New-TimeSpan -Minutes 1) -ExecutionTimeLimit (New-TimeSpan -Seconds 0)

# Si la tarea ya existe, actualizarla de forma idempotente
if (Get-ScheduledTask -TaskName $TaskName -ErrorAction SilentlyContinue) {
    Unregister-ScheduledTask -TaskName $TaskName -Confirm:$false
}

Register-ScheduledTask -TaskName $TaskName -Action $Action -Trigger $Trigger -Principal $Principal -Settings $Settings | Out-Null
Start-ScheduledTask -TaskName $TaskName -ErrorAction SilentlyContinue

Write-Host "[OK] Tarea programada '$TaskName' creada e iniciada exitosamente." -ForegroundColor Green
Write-Host ""
Write-Host "Instalacion de Omni Agent completada con exito." -ForegroundColor Cyan
Write-Host "Device ID: $DeviceId" -ForegroundColor Yellow
Write-Host "Servidor:  $ServerUrl" -ForegroundColor Yellow
