import { Injectable, computed, inject, signal } from '@angular/core';
import { HttpClient } from '@angular/common/http';
import { firstValueFrom } from 'rxjs';

export interface SystemInfo {
  cpu_model?: string; cpu_cores?: number; ram_total_bytes?: number; os_version?: string;
  agent_version?: string; public_ip?: string; network_name?: string;
}
export interface Telemetry {
  cpu_usage_pct?: number; ram_usage_pct?: number; disk_usage_pct?: number; battery_pct?: number | null;
  is_charging?: boolean | null; network_name?: string; public_ip?: string; recorded_at?: string;
}
export interface Device {
  id: string; name: string; os: string; platform: string; status: 'online' | 'offline'; paused: boolean;
  last_seen_at: string; system_info?: SystemInfo; telemetry?: Telemetry | null;
}
export interface Command {
  id: string; device_id: string; type: string; payload: Record<string, any>; status: string; actor: string;
  exit_code: number; output: string; error?: string; created_at: string; completed_at?: string;
}
export interface DeviceToken {
  id: string; name: string; device_id?: string; created_at: string; last_used_at?: string; revoked_at?: string;
}
export interface DeviceEvent { event_type: string; severity: string; message: string; created_at: string; }
export interface ControlState { paused_all: boolean; paused_devices: string[]; }

const API = '/api/v1';

/** All panel data, shared by the pages; refreshed by the shell every few seconds. */
@Injectable({ providedIn: 'root' })
export class Api {
  private http = inject(HttpClient);

  readonly devices = signal<Device[]>([]);
  readonly control = signal<ControlState>({ paused_all: false, paused_devices: [] });
  readonly refreshedAt = signal<Date | null>(null);
  readonly error = signal<string | null>(null);
  readonly online = computed(() => this.devices().filter((d) => d.status === 'online').length);

  private get<T>(path: string) { return firstValueFrom(this.http.get<T>(API + path)); }
  private send<T>(method: string, path: string, body?: unknown) {
    return firstValueFrom(this.http.request<T>(method, API + path, { body }));
  }

  async refreshDevices(): Promise<void> {
    try {
      const [devices, control] = await Promise.all([this.get<Device[]>('/devices'), this.get<ControlState>('/control')]);
      const tele = await Promise.all((devices ?? []).map((d) =>
        this.get<Telemetry[]>(`/devices/${encodeURIComponent(d.id)}/telemetry?limit=1`).then((t) => t?.[0] ?? null).catch(() => null)));
      (devices ?? []).forEach((d, i) => (d.telemetry = tele[i]));
      this.devices.set(devices ?? []);
      this.control.set(control);
      this.refreshedAt.set(new Date());
      this.error.set(null);
    } catch (e: any) {
      this.error.set(errorText(e));
    }
  }

  deviceName(id: string): string { return this.devices().find((d) => d.id === id)?.name ?? id; }

  async setPaused(paused: boolean, deviceId = ''): Promise<void> {
    this.control.set(await this.send<ControlState>('POST', '/control', { paused, device_id: deviceId }));
    await this.refreshDevices();
  }

  commands(opts: { deviceId?: string; before?: string; limit?: number }) {
    const q = new URLSearchParams({ limit: String(opts.limit ?? 60), preview: '4000' });
    if (opts.deviceId) q.set('device_id', opts.deviceId);
    if (opts.before) q.set('before', opts.before);
    return this.get<Command[]>('/commands?' + q);
  }
  events(id: string) { return this.get<DeviceEvent[]>(`/devices/${encodeURIComponent(id)}/events?limit=100`); }
  liveTelemetry(id: string) { return this.get<Telemetry>(`/devices/${encodeURIComponent(id)}/telemetry/live`); }
  screenshot(id: string, maxWidth = 2400) {
    return firstValueFrom(this.http.get(`${API}/devices/${encodeURIComponent(id)}/screenshot?max_width=${maxWidth}`, { responseType: 'blob' }));
  }
  tokens() { return this.get<DeviceToken[]>('/device-tokens'); }
  createToken(name: string) { return this.send<{ id: string; name: string; token: string }>('POST', '/device-tokens', { name }); }
  revokeToken(id: string) { return this.send('DELETE', `/device-tokens/${encodeURIComponent(id)}`); }
}

export function errorText(e: any): string {
  return e?.error?.error ?? e?.message ?? String(e);
}

// ---------- formatting shared by the pages ----------
const fmtDateTime = new Intl.DateTimeFormat('es-CO', { dateStyle: 'short', timeStyle: 'medium' });
export const fmtClock = new Intl.DateTimeFormat('es-CO', { hour: '2-digit', minute: '2-digit', second: '2-digit' });
export const dateTime = (iso?: string) => (iso ? fmtDateTime.format(new Date(iso)) : '—');

export function ago(iso?: string): string {
  if (!iso) return '—';
  const s = (Date.now() - new Date(iso).getTime()) / 1000;
  if (s < 60) return 'hace segundos';
  if (s < 3600) return `hace ${Math.round(s / 60)} min`;
  if (s < 86400) return `hace ${Math.round(s / 3600)} h`;
  return `hace ${Math.round(s / 86400)} d`;
}

export function bytes(n?: number): string {
  if (!n) return '—';
  const u = ['B', 'KB', 'MB', 'GB', 'TB'];
  let i = 0;
  while (n >= 1024 && i < u.length - 1) { n /= 1024; i++; }
  return `${n.toFixed(n < 10 && i > 0 ? 1 : 0)} ${u[i]}`;
}
