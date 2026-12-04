// Panel kit: toasts, confirmations, the CSRF header, small formatters.
// Shared (copied) by every panel so they look and behave the same.
import { Injectable, inject } from '@angular/core';
import { HttpInterceptorFn } from '@angular/common/http';
import { TuiDialogService, TuiNotificationService } from '@taiga-ui/core';
import { TUI_CONFIRM, TuiConfirmData } from '@taiga-ui/kit';
import { firstValueFrom } from 'rxjs';

/** Every panel request carries X-Panel: 1; servers (or nginx) refuse writes
 *  without it: the browser sends the nginx password by itself, a cross-site
 *  form or image cannot send this header. */
export const panelHeader: HttpInterceptorFn = (req, next) => next(req.clone({ setHeaders: { 'X-Panel': '1' } }));

export type Tone = 'positive' | 'negative' | 'warning' | 'info';

@Injectable({ providedIn: 'root' })
export class Ui {
  private alerts = inject(TuiNotificationService);
  private dialogs = inject(TuiDialogService);

  toast(message: string, tone: Tone = 'info', label?: string): void {
    this.alerts.open(message, { appearance: tone, label, autoClose: tone === 'negative' ? 7000 : 3500 }).subscribe();
  }

  error(label: string, e: unknown): void { this.toast(errorText(e), 'negative', label); }

  confirm(label: string, content: string, yes = 'Confirmar', danger = true): Promise<boolean> {
    const data: TuiConfirmData = { content, yes, no: 'Cancelar', appearance: danger ? 'negative' : 'primary' };
    return firstValueFrom(this.dialogs.open<boolean>(TUI_CONFIRM, { label, size: 's', data }), { defaultValue: false });
  }

  async copy(text: string): Promise<void> {
    try {
      await navigator.clipboard.writeText(text);
      this.toast('Copiado al portapapeles', 'positive');
    } catch {
      this.toast('Selecciónalo y cópialo a mano', 'warning');
    }
  }
}

export function errorText(e: any): string {
  return e?.error?.error ?? e?.error?.detail ?? e?.error?.message ?? e?.message ?? String(e);
}

const fmtDateTime = new Intl.DateTimeFormat('es-CO', { dateStyle: 'short', timeStyle: 'medium' });
export const fmtClock = new Intl.DateTimeFormat('es-CO', { hour: '2-digit', minute: '2-digit', second: '2-digit' });
export const dateTime = (iso?: string | null) => (iso ? fmtDateTime.format(new Date(iso)) : '—');

export function ago(iso?: string | null): string {
  if (!iso) return '—';
  const s = (Date.now() - new Date(iso).getTime()) / 1000;
  if (s < 60) return 'hace segundos';
  if (s < 3600) return `hace ${Math.round(s / 60)} min`;
  if (s < 86400) return `hace ${Math.round(s / 3600)} h`;
  return `hace ${Math.round(s / 86400)} d`;
}

export function bytes(n?: number | null): string {
  if (!n) return '—';
  const u = ['B', 'KB', 'MB', 'GB', 'TB'];
  let i = 0;
  while (n >= 1024 && i < u.length - 1) { n /= 1024; i++; }
  return `${n.toFixed(n < 10 && i > 0 ? 1 : 0)} ${u[i]}`;
}
