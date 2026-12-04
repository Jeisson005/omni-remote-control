import { Component, OnDestroy, inject, signal } from '@angular/core';
import { DecimalPipe } from '@angular/common';
import { ButtonModule } from 'primeng/button';
import { CardModule } from 'primeng/card';
import { DialogModule } from 'primeng/dialog';
import { ProgressBarModule } from 'primeng/progressbar';
import { SkeletonModule } from 'primeng/skeleton';
import { TableModule } from 'primeng/table';
import { TagModule } from 'primeng/tag';
import { TooltipModule } from 'primeng/tooltip';
import { MessageService } from 'primeng/api';
import { Api, Device, DeviceEvent, ago, bytes, dateTime, errorText, fmtClock } from '../api';

@Component({
  selector: 'app-devices',
  imports: [DecimalPipe, ButtonModule, CardModule, DialogModule, ProgressBarModule, SkeletonModule, TableModule, TagModule, TooltipModule],
  templateUrl: './devices.html',
  styleUrl: './devices.scss',
})
export class DevicesPage implements OnDestroy {
  protected api = inject(Api);
  private toast = inject(MessageService);
  protected readonly ago = ago;
  protected readonly bytes = bytes;
  protected readonly dateTime = dateTime;

  protected shot = signal<{ device: Device; url?: string; at?: string; loading: boolean; error?: string } | null>(null);
  protected shotOpen = false;
  protected events = signal<{ device: Device; rows: DeviceEvent[]; loading: boolean } | null>(null);
  protected eventsOpen = false;
  protected busy = signal<Record<string, boolean>>({});

  devicePaused(d: Device): boolean { return this.api.control().paused_devices.includes(d.id); }

  severity(d: Device): 'success' | 'secondary' { return d.status === 'online' ? 'success' : 'secondary'; }

  meterClass(v?: number): string { return v != null && v > 85 ? 'hot' : ''; }

  async showScreenshot(d: Device): Promise<void> {
    const prev = this.shot()?.url;
    this.shot.set({ device: d, url: prev, loading: true });
    this.shotOpen = true;
    try {
      const blob = await this.api.screenshot(d.id);
      if (prev) URL.revokeObjectURL(prev);
      this.shot.set({ device: d, url: URL.createObjectURL(blob), at: fmtClock.format(new Date()), loading: false });
    } catch (e) {
      this.shot.set({ device: d, loading: false, error: errorText(e) });
    }
  }

  async liveTelemetry(d: Device): Promise<void> {
    this.setBusy(d.id, true);
    try {
      const t = await this.api.liveTelemetry(d.id);
      this.api.devices.update((list) => list.map((x) => (x.id === d.id ? { ...x, telemetry: t } : x)));
      this.toast.add({ severity: 'success', summary: `Telemetría de ${d.name} actualizada`, life: 2500 });
    } catch (e) {
      this.toast.add({ severity: 'error', summary: 'Telemetría en vivo', detail: errorText(e), life: 6000 });
    } finally {
      this.setBusy(d.id, false);
    }
  }

  async showEvents(d: Device): Promise<void> {
    this.events.set({ device: d, rows: [], loading: true });
    this.eventsOpen = true;
    try {
      this.events.set({ device: d, rows: await this.api.events(d.id), loading: false });
    } catch (e) {
      this.eventsOpen = false;
      this.toast.add({ severity: 'error', summary: 'Eventos', detail: errorText(e), life: 6000 });
    }
  }

  async togglePause(d: Device): Promise<void> {
    const pause = !this.devicePaused(d);
    try {
      await this.api.setPaused(pause, d.id);
      this.toast.add({ severity: pause ? 'warn' : 'success', summary: pause ? `Control de ${d.name} en pausa` : `Control de ${d.name} reanudado`, life: 3000 });
    } catch (e) {
      this.toast.add({ severity: 'error', summary: 'Pausa', detail: errorText(e), life: 6000 });
    }
  }

  eventSeverity(s: string): 'info' | 'warn' | 'danger' | 'secondary' {
    return s === 'warning' ? 'warn' : s === 'error' ? 'danger' : s === 'info' ? 'info' : 'secondary';
  }

  private setBusy(id: string, v: boolean): void { this.busy.update((b) => ({ ...b, [id]: v })); }

  ngOnDestroy(): void {
    const url = this.shot()?.url;
    if (url) URL.revokeObjectURL(url);
  }
}
