import { Component, DestroyRef, inject } from '@angular/core';
import { RouterLink, RouterLinkActive, RouterOutlet } from '@angular/router';
import { TuiButton, TuiIcon, TuiNotification, TuiRoot } from '@taiga-ui/core';
import { TuiTabs } from '@taiga-ui/kit';
import { Api } from './api';
import { Ui, fmtClock } from './kit/ui';

@Component({
  selector: 'app-root',
  imports: [RouterOutlet, RouterLink, RouterLinkActive, TuiRoot, TuiButton, TuiIcon, TuiNotification, TuiTabs],
  templateUrl: './app.html',
})
export class App {
  protected api = inject(Api);
  private ui = inject(Ui);
  protected readonly clock = fmtClock;
  protected readonly tabs = [
    { path: '/equipos', label: 'Equipos', icon: '@tui.monitor' },
    { path: '/actividad', label: 'Actividad', icon: '@tui.history' },
    { path: '/llaves', label: 'Llaves', icon: '@tui.key-round' },
  ];

  constructor() {
    this.api.refreshDevices();
    const timer = setInterval(() => { if (!document.hidden) this.api.refreshDevices(); }, 10000);
    inject(DestroyRef).onDestroy(() => clearInterval(timer));
  }

  async togglePauseAll(): Promise<void> {
    const pause = !this.api.control().paused_all;
    if (pause && !(await this.ui.confirm('Pausar todo el control',
      'Los agentes de IA no podrán ejecutar nada en ningún equipo hasta que lo reanudes. Tú, desde el panel, sí.', 'Pausar'))) {
      return;
    }
    try {
      await this.api.setPaused(pause);
      this.ui.toast(pause ? 'Control en pausa' : 'Control reanudado', pause ? 'warning' : 'positive');
    } catch (e) {
      this.ui.error('No se pudo cambiar la pausa', e);
    }
  }
}
