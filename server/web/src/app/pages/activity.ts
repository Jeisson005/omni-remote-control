import { Component, OnDestroy, computed, inject, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { JsonPipe } from '@angular/common';
import { ButtonModule } from 'primeng/button';
import { IconFieldModule } from 'primeng/iconfield';
import { InputIconModule } from 'primeng/inputicon';
import { InputTextModule } from 'primeng/inputtext';
import { SelectModule } from 'primeng/select';
import { TableModule } from 'primeng/table';
import { TagModule } from 'primeng/tag';
import { TooltipModule } from 'primeng/tooltip';
import { MessageService } from 'primeng/api';
import { Api, Command, dateTime, errorText } from '../api';

type Severity = 'success' | 'info' | 'warn' | 'danger' | 'secondary' | 'contrast';
const PAGE = 60;

const ACTORS: Record<string, { label: string; icon: string; severity: Severity }> = {
  mcp: { label: 'IA', icon: 'pi pi-sparkles', severity: 'info' },
  rest: { label: 'API', icon: 'pi pi-code', severity: 'warn' },
  panel: { label: 'Panel', icon: 'pi pi-user', severity: 'success' },
};

@Component({
  selector: 'app-activity',
  imports: [FormsModule, JsonPipe, ButtonModule, IconFieldModule, InputIconModule, InputTextModule, SelectModule, TableModule, TagModule, TooltipModule],
  templateUrl: './activity.html',
  styleUrl: './activity.scss',
})
export class ActivityPage implements OnDestroy {
  protected api = inject(Api);
  private toast = inject(MessageService);
  protected readonly dateTime = dateTime;
  protected readonly actors = ACTORS;

  protected rows = signal<Command[]>([]);
  protected loading = signal(true);
  protected hasMore = signal(false);
  protected expanded: Record<string, boolean> = {};

  protected deviceFilter = signal<string>('');
  protected actorFilter = signal<string>('');
  protected text = signal('');

  protected deviceOptions = computed(() => [{ label: 'Todos los equipos', value: '' },
    ...this.api.devices().map((d) => ({ label: d.name, value: d.id }))]);
  protected actorOptions = [{ label: 'Todos los orígenes', value: '' },
    ...Object.entries(ACTORS).map(([value, a]) => ({ label: a.label + (value === 'mcp' ? ' (MCP)' : ''), value }))];

  protected filtered = computed(() => {
    const actor = this.actorFilter();
    const q = this.text().trim().toLowerCase();
    return this.rows().filter((c) => (!actor || c.actor === actor) &&
      (!q || `${this.summary(c)} ${c.output ?? ''} ${c.error ?? ''} ${JSON.stringify(c.payload ?? {})}`.toLowerCase().includes(q)));
  });

  private timer = setInterval(() => { if (!document.hidden && this.rows().length <= PAGE) this.load(); }, 10000);

  constructor() { this.load(); }

  async load(more = false): Promise<void> {
    if (!more) this.loading.set(this.rows().length === 0);
    try {
      const before = more ? this.rows().at(-1)?.created_at : undefined;
      const page = await this.api.commands({ deviceId: this.deviceFilter() || undefined, before, limit: PAGE });
      this.rows.set(more ? [...this.rows(), ...page] : page);
      this.hasMore.set(page.length === PAGE);
    } catch (e) {
      this.toast.add({ severity: 'error', summary: 'Actividad', detail: errorText(e), life: 6000 });
    } finally {
      this.loading.set(false);
    }
  }

  setDevice(id: string): void { this.deviceFilter.set(id); this.rows.set([]); this.load(); }

  actor(c: Command) { return ACTORS[c.actor] ?? { label: c.actor || '—', icon: 'pi pi-question', severity: 'secondary' as Severity }; }

  status(c: Command): { label: string; severity: Severity } {
    switch (c.status) {
      case 'completed': return c.exit_code === 0 ? { label: 'ok', severity: 'success' } : { label: `salida ${c.exit_code}`, severity: 'warn' };
      case 'failed': return { label: 'falló', severity: 'danger' };
      case 'timeout': return { label: 'sin respuesta', severity: 'danger' };
      case 'blocked': return { label: 'bloqueado (pausa)', severity: 'warn' };
      case 'pending': return { label: 'en curso', severity: 'info' };
      default: return { label: c.status, severity: 'secondary' };
    }
  }

  duration(c: Command): string {
    if (!c.completed_at) return '—';
    const ms = new Date(c.completed_at).getTime() - new Date(c.created_at).getTime();
    return ms < 1000 ? `${ms} ms` : `${(ms / 1000).toFixed(1)} s`;
  }

  summary(c: Command): string {
    const p = c.payload ?? {};
    const cut = (s?: string, n = 90) => (s && s.length > n ? s.slice(0, n) + '…' : s ?? '');
    switch (c.type) {
      case 'shell': return '$ ' + cut(p['command'], 160);
      case 'gui_click': return `clic${p['button'] && p['button'] !== 1 ? ` (botón ${p['button']})` : ''} en (${p['x'] ?? '?'}, ${p['y'] ?? '?'})`;
      case 'gui_double_click': return `doble clic en (${p['x'] ?? '?'}, ${p['y'] ?? '?'})`;
      case 'gui_move': return `mover ratón a (${p['x']}, ${p['y']})`;
      case 'gui_scroll': return `scroll ${p['direction'] ?? 'down'} ×${p['amount'] ?? 3}`;
      case 'gui_type': return `escribir «${cut(p['text'], 80)}»`;
      case 'gui_key': return `tecla ${p['key']}`;
      case 'gui_screenshot': return 'captura de pantalla' + (p['width'] ? ` (recorte ${p['width']}×${p['height']})` : '');
      case 'gui_list_windows': return 'listar ventanas';
      case 'gui_focus_window': return `enfocar ventana ${p['window_id'] ?? ''}`;
      case 'gui_close_window': return `cerrar ventana ${p['window_id'] ?? ''}`;
      case 'gui_mouse_location': return 'posición del ratón';
      case 'collect_telemetry': return 'telemetría en vivo';
      case 'send_sms': return `enviar SMS a ${p['address']}`;
      case 'get_sms': return 'leer SMS';
      case 'get_notifications': return 'leer notificaciones';
      case 'notification_action': return 'acción en notificación';
      default: return c.type;
    }
  }

  ngOnDestroy(): void { clearInterval(this.timer); }
}
