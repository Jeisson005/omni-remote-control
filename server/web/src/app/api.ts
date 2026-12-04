import { Injectable, computed, inject, signal } from '@angular/core';
import { HttpClient } from '@angular/common/http';
import { firstValueFrom } from 'rxjs';
import { errorText } from './kit/ui';

export interface SystemInfo {
  cpu_model?: string; cpu_cores?: number; ram_total_bytes?: number; disk_total_bytes?: number; os_version?: string;
  kernel_version?: string; arch?: string; ip_address?: string; mac_address?: string; timezone?: string;
  agent_version?: string; public_ip?: string; network_name?: string;
  capabilities?: Record<string, string> | null;
}
export interface WindowInfo { id: string; title: string; class?: string; }
export interface ProcessInfo { pid: number; name: string; cpu: number; memory: number; }
export interface Telemetry {
  // nil = the client cannot report it (e.g. CPU on Android): the panel hides it
  cpu_usage_pct?: number | null; ram_usage_pct?: number; ram_used_bytes?: number; disk_usage_pct?: number;
  battery_pct?: number | null; is_charging?: boolean | null; network_name?: string; public_ip?: string;
  uptime_seconds?: number; latitude?: number | null; longitude?: number | null; accuracy_m?: number | null;
  open_windows?: WindowInfo[]; top_processes?: ProcessInfo[]; recorded_at?: string;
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
  /** Telemetry history since an ISO instant (the charts ask for 8–72 h). */
  telemetryHistory(id: string, sinceISO: string, limit = 2000) {
    return this.get<Telemetry[]>(`/devices/${encodeURIComponent(id)}/telemetry?since=${encodeURIComponent(sinceISO)}&limit=${limit}`);
  }
  screenshot(id: string, maxWidth = 2400) {
    return firstValueFrom(this.http.get(`${API}/devices/${encodeURIComponent(id)}/screenshot?max_width=${maxWidth}`, { responseType: 'blob' }));
  }
  tokens() { return this.get<DeviceToken[]>('/device-tokens'); }
  createToken(name: string) { return this.send<{ id: string; name: string; token: string }>('POST', '/device-tokens', { name }); }
  revokeToken(id: string) { return this.send('DELETE', `/device-tokens/${encodeURIComponent(id)}`); }
}

