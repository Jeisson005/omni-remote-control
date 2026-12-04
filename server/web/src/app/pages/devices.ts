import { Component, OnDestroy, inject, signal } from '@angular/core';
import { DecimalPipe } from '@angular/common';
import { TuiButton, TuiDialog, TuiHint, TuiIcon, TuiLoader } from '@taiga-ui/core';
import { TuiBadge, TuiButtonLoading, TuiProgress } from '@taiga-ui/kit';
import { TuiTable } from '@taiga-ui/addon-table';
import { Api, Device, DeviceEvent } from '../api';
import { Ui, ago, bytes, dateTime, fmtClock } from '../kit/ui';

@Component({
  selector: 'app-devices',
  imports: [TuiButtonLoading, DecimalPipe, TuiButton, TuiDialog, TuiHint, TuiIcon, TuiLoader, TuiBadge, TuiProgress, TuiTable],
  templateUrl: './devices.html',
  styleUrl: './devices.less',
})
export class DevicesPage implements OnDestroy {
  protected api = inject(Api);
  private ui = inject(Ui);
  protected readonly ago = ago;
  protected readonly bytes = bytes;
  protected readonly dateTime = dateTime;

  protected shot = signal<{ device: Device; url?: string; at?: string; loading: boolean; error?: string } | null>(null);
  protected shotOpen = false;
  protected events = signal<{ device: Device; rows: DeviceEvent[]; loading: boolean } | null>(null);
  protected eventsOpen = false;
  protected busy = signal<Record<string, boolean>>({});

  devicePaused(d: Device): boolean { return this.api.control().paused_devices.includes(d.id); }
  osIcon(d: Device): string { return d.os === 'android' ? '@tui.smartphone' : d.os === 'windows' ? '@tui.app-window' : '@tui.monitor'; }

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
