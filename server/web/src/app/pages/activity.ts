import { Component, OnDestroy, computed, inject, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { JsonPipe } from '@angular/common';
import { TuiButton, TuiDataList, TuiHint, TuiIcon, TuiInput, TuiLoader, TuiTextfield } from '@taiga-ui/core';
import { TuiBadge, TuiChevron, TuiDataListWrapper, TuiSegmented, TuiSelect } from '@taiga-ui/kit';
import { TuiTable } from '@taiga-ui/addon-table';
import { Api, Command } from '../api';
import { Ui, dateTime } from '../kit/ui';

const PAGE = 60;
const ACTORS: Record<string, { label: string; tone: string }> = {
  mcp: { label: 'IA', tone: 'info' },
  rest: { label: 'API', tone: 'warning' },
  panel: { label: 'Panel', tone: 'positive' },
};

@Component({
  selector: 'app-activity',
  imports: [FormsModule, JsonPipe, TuiInput, TuiButton, TuiDataList, TuiHint, TuiIcon, TuiLoader, TuiTextfield, TuiBadge, TuiChevron,
    TuiDataListWrapper, TuiSegmented, TuiSelect, TuiTable],
  templateUrl: './activity.html',
  styleUrl: './activity.less',
})
export class ActivityPage implements OnDestroy {
  protected api = inject(Api);
  private ui = inject(Ui);
  protected readonly dateTime = dateTime;

  protected rows = signal<Command[]>([]);
  protected loading = signal(true);
  protected hasMore = signal(false);
  protected open = signal<Set<string>>(new Set());

  protected readonly allDevices = 'Todos los equipos';
  protected deviceName = this.allDevices;
  protected deviceItems = computed(() => [this.allDevices, ...this.api.devices().map((d) => d.name)]);
  protected actorIndex = signal(0);
  protected readonly actorKeys = ['', 'mcp', 'rest', 'panel'];
  protected text = signal('');

  protected filtered = computed(() => {
    const actor = this.actorKeys[this.actorIndex()];
    const q = this.text().trim().toLowerCase();
    return this.rows().filter((c) => (!actor || c.actor === actor) &&
      (!q || `${this.summary(c)} ${c.output ?? ''} ${c.error ?? ''} ${JSON.stringify(c.payload ?? {})}`.toLowerCase().includes(q)));
  });

  private timer = setInterval(() => { if (!document.hidden && this.rows().length <= PAGE) this.load(); }, 10000);

  constructor() { this.load(); }

  private deviceId(): string | undefined {
    return this.api.devices().find((d) => d.name === this.deviceName)?.id;
  }

  async load(more = false): Promise<void> {
    if (!more && this.rows().length === 0) this.loading.set(true);
    try {
      const before = more ? this.rows().at(-1)?.created_at : undefined;
      const page = await this.api.commands({ deviceId: this.deviceId(), before, limit: PAGE });
      this.rows.set(more ? [...this.rows(), ...page] : page);
      this.hasMore.set(page.length === PAGE);
    } catch (e) {
      this.ui.error('Actividad', e);
    } finally {
      this.loading.set(false);
    }
  }

  setDevice(name: string): void { this.deviceName = name || this.allDevices; this.rows.set([]); this.load(); }

  toggle(id: string): void {
    this.open.update((s) => { const n = new Set(s); n.has(id) ? n.delete(id) : n.add(id); return n; });
  }

  actor(c: Command) { return ACTORS[c.actor] ?? { label: c.actor || '—', tone: 'neutral' }; }

  status(c: Command): { label: string; tone: string } {
    switch (c.status) {
      case 'completed': return c.exit_code === 0 ? { label: 'ok', tone: 'positive' } : { label: `salida ${c.exit_code}`, tone: 'warning' };
      case 'failed': return { label: 'falló', tone: 'negative' };
      case 'timeout': return { label: 'sin respuesta', tone: 'negative' };
      case 'blocked': return { label: 'bloqueado (pausa)', tone: 'warning' };
      case 'pending': return { label: 'en curso', tone: 'info' };
      default: return { label: c.status, tone: 'neutral' };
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
