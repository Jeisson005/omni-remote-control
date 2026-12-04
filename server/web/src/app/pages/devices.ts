import { Component, OnDestroy, inject, signal } from '@angular/core';
import { DecimalPipe } from '@angular/common';
import { TuiButton, TuiDialog, TuiHint, TuiIcon, TuiLoader } from '@taiga-ui/core';
import { TuiBadge, TuiButtonLoading, TuiProgress, TuiSegmented } from '@taiga-ui/kit';
import { TuiTable } from '@taiga-ui/addon-table';
import { Api, Device, DeviceEvent } from '../api';
import { Ui, ago, bytes, dateTime, fmtClock } from '../kit/ui';
import { ChartPoint, LineChart } from './chart';

type MetricKey = 'cpu_usage_pct' | 'ram_usage_pct' | 'disk_usage_pct' | 'battery_pct';

interface ChartState {
  device: Device; key: MetricKey; title: string; icon: string; hours: number; loading: boolean;
  points: ChartPoint[]; summary?: { last: number; avg: number; max: number };
}
interface SeriesRow { value: string; first: number; last: number; count: number; }
interface SeriesState {
  device: Device; kind: 'network' | 'public_ip'; title: string; icon: string; hours: number; loading: boolean;
  from: number; to: number; rows: SeriesRow[];
}

@Component({
  selector: 'app-devices',
  imports: [DecimalPipe, TuiButton, TuiDialog, TuiHint, TuiIcon, TuiLoader, TuiBadge, TuiButtonLoading, TuiProgress, TuiSegmented, TuiTable, LineChart],
  templateUrl: './devices.html',
  styleUrl: './devices.less',
})
export class DevicesPage implements OnDestroy {
  protected api = inject(Api);
  private ui = inject(Ui);
  protected readonly ago = ago;
  protected readonly bytes = bytes;
  protected readonly dateTime = dateTime;
  protected readonly hours = [8, 12, 24, 48, 72];

  protected shot = signal<{ device: Device; url?: string; at?: string; loading: boolean; error?: string } | null>(null);
  protected shotOpen = false;
  protected events = signal<{ device: Device; rows: DeviceEvent[]; loading: boolean } | null>(null);
  protected eventsOpen = false;
  protected busy = signal<Record<string, boolean>>({});

  protected chart = signal<ChartState | null>(null);
  protected chartOpen = false;
  protected series = signal<SeriesState | null>(null);
  protected seriesOpen = false;
  protected detailsDevice = signal<Device | null>(null);
  protected detailsOpen = false;

  private readonly metrics: Record<MetricKey, { title: string; icon: string }> = {
    cpu_usage_pct: { title: 'CPU', icon: '@tui.cpu' },
    ram_usage_pct: { title: 'RAM', icon: '@tui.memory-stick' },
    battery_pct: { title: 'Batería', icon: '@tui.battery-full' },
    disk_usage_pct: { title: 'Disco', icon: '@tui.hard-drive' },
  };

  devicePaused(d: Device): boolean { return this.api.control().paused_devices.includes(d.id); }
  osIcon(d: Device): string { return d.os === 'android' ? '@tui.smartphone' : d.os === 'windows' ? '@tui.app-window' : '@tui.monitor'; }

  uptime(sec?: number): string {
    if (!sec) return '—';
    const d = Math.floor(sec / 86400);
    const h = Math.floor((sec % 86400) / 3600);
    const m = Math.floor((sec % 3600) / 60);
    return d ? `${d} d ${h} h` : h ? `${h} h ${m} min` : `${m} min`;
  }

  dt(t: number): string { return dateTime(new Date(t).toISOString()); }

  private readonly CAPS = [
    { key: 'shell', icon: '@tui.terminal', label: 'Terminal', hint: 'Comandos por consola' },
    { key: 'gui_structured', icon: '@tui.mouse-pointer', label: 'GUI por estructura', hint: 'Control de la GUI leyendo ventanas o árboles de elementos, sin capturas' },
    { key: 'gui_visual', icon: '@tui.eye', label: 'GUI por capturas', hint: 'Control de la GUI a partir de capturas de pantalla (clic en coordenadas)' },
    { key: 'browser', icon: '@tui.globe', label: 'Navegador de la máquina', hint: 'Control estructurado del navegador propio del equipo' },
  ];

  /** What this client can do, and how well ("yes", "partial", "no"). Falls back
   *  to a per-OS default for agents that do not declare capabilities (old
   *  builds, Android before its first control session). */
  capabilities(d: Device): { key: string; icon: string; label: string; hint: string; level: 'yes' | 'partial' | 'no'; tip: string }[] {
    const declared = d.system_info?.capabilities;
    const fallback: Record<string, string> = d.os === 'android'
      ? { shell: 'no', gui_structured: 'yes', gui_visual: 'yes', browser: 'no' }
      : d.os === 'linux' || d.os === 'windows'
        ? { shell: 'yes', gui_structured: 'partial', gui_visual: 'yes', browser: 'no' }
        : {};
    const map = declared && Object.keys(declared).length ? declared : fallback;
    return this.CAPS.map((c) => {
      const level = (map[c.key] as 'yes' | 'partial' | 'no') ?? 'no';
      const word = level === 'yes' ? 'disponible' : level === 'partial' ? 'parcial' : 'no disponible';
      return { ...c, level, tip: `${c.hint}: ${word}` };
    });
  }

  /** Maps link built from the numbers the phone sent (no free text). */
  mapsUrl(d: Device): string {
    return `https://www.google.com/maps?q=${d.telemetry!.latitude},${d.telemetry!.longitude}`;
  }

  // ---------- metric history ----------
  async openChart(d: Device, key: MetricKey): Promise<void> {
    const meta = this.metrics[key];
    this.chart.set({ device: d, key, ...meta, hours: 24, loading: true, points: [] });
    this.chartOpen = true;
    await this.loadChart();
  }

  async setChartRange(index: number): Promise<void> {
    const c = this.chart();
    if (!c) return;
    this.chart.set({ ...c, hours: this.hours[index], loading: true });
    await this.loadChart();
  }

  private async loadChart(): Promise<void> {
    const c = this.chart();
    if (!c) return;
    const since = new Date(Date.now() - c.hours * 3600_000).toISOString();
    try {
      const rows = await this.api.telemetryHistory(c.device.id, since);
      const cur = this.chart();
      if (!cur || cur.device.id !== c.device.id || cur.key !== c.key || cur.hours !== c.hours) return; // range changed meanwhile
      const points: ChartPoint[] = rows
        .map((r) => ({ t: +new Date(r.recorded_at ?? 0), raw: (r as any)[c.key] }))
        .filter((p) => Number.isFinite(p.t) && p.raw !== null && p.raw !== undefined && Number.isFinite(Number(p.raw)))
        .map((p) => ({ t: p.t, v: Number(p.raw) }))
        .sort((a, b) => a.t - b.t);
      const summary = points.length
        ? {
            last: points[points.length - 1].v,
            avg: points.reduce((n, p) => n + p.v, 0) / points.length,
            max: Math.max(...points.map((p) => p.v)),
          }
        : undefined;
      this.chart.set({ ...cur, loading: false, points, summary });
    } catch (e) {
      this.ui.error('Historial', e);
      this.chart.update((x) => (x ? { ...x, loading: false } : x));
    }
  }

  // ---------- network / public IP history ----------
  async openSeries(d: Device, kind: 'network' | 'public_ip'): Promise<void> {
    this.series.set({
      device: d, kind, title: kind === 'network' ? 'Redes' : 'IPs públicas',
      icon: kind === 'network' ? '@tui.wifi' : '@tui.globe', hours: 24, loading: true,
      from: Date.now() - 24 * 3600_000, to: Date.now(), rows: [],
    });
    this.seriesOpen = true;
    await this.loadSeries();
  }

  async setSeriesRange(index: number): Promise<void> {
    const s = this.series();
    if (!s) return;
    const hours = this.hours[index];
    this.series.set({ ...s, hours, loading: true, from: Date.now() - hours * 3600_000, to: Date.now() });
    await this.loadSeries();
  }

  private async loadSeries(): Promise<void> {
    const s = this.series();
    if (!s) return;
    const since = new Date(s.from).toISOString();
    try {
      const rows = await this.api.telemetryHistory(s.device.id, since);
      const cur = this.series();
      if (!cur || cur.device.id !== s.device.id || cur.kind !== s.kind || cur.hours !== s.hours) return;
      const field = s.kind === 'network' ? 'network_name' : 'public_ip';
      const map = new Map<string, SeriesRow>();
      for (const r of rows) {
        const value = ((r as any)[field] as string | undefined)?.trim();
        if (!value) continue;
        const t = +new Date(r.recorded_at ?? 0);
        if (!Number.isFinite(t)) continue;
        const e = map.get(value);
        if (!e) map.set(value, { value, first: t, last: t, count: 1 });
        else { e.first = Math.min(e.first, t); e.last = Math.max(e.last, t); e.count++; }
      }
      const out = [...map.values()].sort((a, b) => b.last - a.last);
      this.series.set({ ...cur, loading: false, rows: out });
    } catch (e) {
      this.ui.error('Historial', e);
      this.series.update((x) => (x ? { ...x, loading: false } : x));
    }
  }

  protected pos(s: SeriesState, t: number): number {
    if (s.to <= s.from) return 0;
    return Math.min(100, Math.max(0, ((t - s.from) / (s.to - s.from)) * 100));
  }
  protected width(s: SeriesState, a: number, b: number): number {
    return Math.max(1, this.pos(s, b) - this.pos(s, a));
  }

  openDetails(d: Device): void { this.detailsDevice.set(d); this.detailsOpen = true; }

  // ---------- existing actions ----------
  async showScreenshot(d: Device): Promise<void> {
    const prev = this.shot()?.url;
    this.shot.set({ device: d, url: prev, loading: true });
    this.shotOpen = true;
    try {
      const blob = await this.api.screenshot(d.id);
      if (prev) URL.revokeObjectURL(prev);
      this.shot.set({ device: d, url: URL.createObjectURL(blob), at: fmtClock.format(new Date()), loading: false });
    } catch (e: any) {
      let msg = e?.message ?? String(e);
      if (e?.error instanceof Blob) { try { msg = JSON.parse(await e.error.text()).error ?? msg; } catch { /* keep */ } }
      this.shot.set({ device: d, loading: false, error: msg });
    }
  }

  async liveTelemetry(d: Device): Promise<void> {
    this.busy.update((b) => ({ ...b, [d.id]: true }));
    try {
      const t = await this.api.liveTelemetry(d.id);
      this.api.devices.update((list) => list.map((x) => (x.id === d.id ? { ...x, telemetry: t } : x)));
      this.ui.toast(`Telemetría de ${d.name} actualizada`, 'positive');
    } catch (e) {
      this.ui.error('Telemetría en vivo', e);
    } finally {
      this.busy.update((b) => ({ ...b, [d.id]: false }));
    }
  }

  async showEvents(d: Device): Promise<void> {
    this.events.set({ device: d, rows: [], loading: true });
    this.eventsOpen = true;
    try {
      this.events.set({ device: d, rows: await this.api.events(d.id), loading: false });
    } catch (e) {
      this.eventsOpen = false;
      this.ui.error('Eventos', e);
    }
  }

  async togglePause(d: Device): Promise<void> {
    const pause = !this.devicePaused(d);
    try {
      await this.api.setPaused(pause, d.id);
      this.ui.toast(pause ? `Control de ${d.name} en pausa` : `Control de ${d.name} reanudado`, pause ? 'warning' : 'positive');
    } catch (e) {
      this.ui.error('Pausa', e);
    }
  }

  eventTone(s: string): string { return s === 'warning' ? 'warning' : s === 'error' ? 'negative' : 'info'; }

  ngOnDestroy(): void {
    const url = this.shot()?.url;
    if (url) URL.revokeObjectURL(url);
  }
}
