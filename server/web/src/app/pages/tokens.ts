import { Component, inject, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { TuiButton, TuiDialog, TuiHint, TuiInput, TuiLoader, TuiNotification, TuiTextfield } from '@taiga-ui/core';
import { TuiBadge, TuiButtonLoading } from '@taiga-ui/kit';
import { TuiTable } from '@taiga-ui/addon-table';
import { Api, DeviceToken } from '../api';
import { Ui, ago, dateTime } from '../kit/ui';

@Component({
  selector: 'app-tokens',
  imports: [TuiButtonLoading, TuiInput, FormsModule, TuiButton, TuiDialog, TuiHint, TuiLoader, TuiNotification, TuiTextfield, TuiBadge, TuiTable],
  templateUrl: './tokens.html',
  styleUrl: './tokens.less',
})
export class TokensPage {
  protected api = inject(Api);
  protected ui = inject(Ui);
  protected readonly ago = ago;
  protected readonly dateTime = dateTime;

  protected tokens = signal<DeviceToken[]>([]);
  protected loading = signal(true);
  protected name = '';
  protected creating = signal(false);
  protected created = signal<{ name: string; token: string } | null>(null);
  protected createdOpen = false;

  constructor() { this.load(); }

  async load(): Promise<void> {
    try {
      this.tokens.set(await this.api.tokens());
    } catch (e) {
      this.ui.error('Llaves', e);
    } finally {
      this.loading.set(false);
    }
  }

  async create(): Promise<void> {
    const name = this.name.trim();
    if (!name) return;
    this.creating.set(true);
    try {
      const t = await this.api.createToken(name);
      this.name = '';
      this.created.set({ name: t.name, token: t.token });
      this.createdOpen = true;
      await this.load();
    } catch (e) {
      this.ui.error('No se pudo crear la llave', e);
    } finally {
      this.creating.set(false);
    }
  }

  async revoke(t: DeviceToken): Promise<void> {
    if (!(await this.ui.confirm(`Revocar «${t.name}»`, 'El equipo se desconecta al instante y necesitará una llave nueva.', 'Revocar'))) return;
    try {
      await this.api.revokeToken(t.id);
      this.ui.toast(`Llave «${t.name}» revocada`, 'positive');
      await Promise.all([this.load(), this.api.refreshDevices()]);
    } catch (e) {
      this.ui.error('No se pudo revocar', e);
    }
  }
}
