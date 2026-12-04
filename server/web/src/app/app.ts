import { Component, DestroyRef, inject } from '@angular/core';
import { RouterLink, RouterLinkActive, RouterOutlet } from '@angular/router';
import { ButtonModule } from 'primeng/button';
import { MessageModule } from 'primeng/message';
import { ToastModule } from 'primeng/toast';
import { ConfirmDialogModule } from 'primeng/confirmdialog';
import { TagModule } from 'primeng/tag';
import { TooltipModule } from 'primeng/tooltip';
import { ConfirmationService, MessageService } from 'primeng/api';
import { Api, errorText, fmtClock } from './api';

@Component({
  selector: 'app-root',
  imports: [RouterOutlet, RouterLink, RouterLinkActive, ButtonModule, MessageModule, ToastModule, ConfirmDialogModule, TagModule, TooltipModule],
  templateUrl: './app.html',
  styleUrl: './app.scss',
})
export class App {
  protected api = inject(Api);
  private toast = inject(MessageService);
  private confirm = inject(ConfirmationService);
  protected readonly clock = fmtClock;
  protected readonly tabs = [
    { path: '/equipos', label: 'Equipos', icon: 'pi pi-desktop' },
    { path: '/actividad', label: 'Actividad', icon: 'pi pi-history' },
    { path: '/llaves', label: 'Llaves', icon: 'pi pi-key' },
  ];

  constructor() {
    this.api.refreshDevices();
    const timer = setInterval(() => { if (!document.hidden) this.api.refreshDevices(); }, 10000);
    inject(DestroyRef).onDestroy(() => clearInterval(timer));
  }

  togglePauseAll(): void {
    const paused = this.api.control().paused_all;
    if (paused) {
      this.setPaused(false);
      return;
    }
    this.confirm.confirm({
      header: 'Pausar todo el control',
      message: 'Los agentes de IA no podrán ejecutar nada en ningún equipo hasta que lo reanudes. Tú, desde el panel, sí.',
      icon: 'pi pi-pause-circle',
      acceptLabel: 'Pausar',
      rejectLabel: 'Cancelar',
      acceptButtonProps: { severity: 'danger' },
      rejectButtonProps: { severity: 'secondary', outlined: true },
      accept: () => this.setPaused(true),
    });
  }

  private async setPaused(paused: boolean): Promise<void> {
    try {
      await this.api.setPaused(paused);
      this.toast.add({ severity: paused ? 'warn' : 'success', summary: paused ? 'Control en pausa' : 'Control reanudado', life: 3000 });
    } catch (e) {
      this.toast.add({ severity: 'error', summary: 'No se pudo cambiar la pausa', detail: errorText(e), life: 6000 });
    }
  }
}
