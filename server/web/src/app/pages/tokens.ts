import { Component, inject, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { ButtonModule } from 'primeng/button';
import { DialogModule } from 'primeng/dialog';
import { InputTextModule } from 'primeng/inputtext';
import { MessageModule } from 'primeng/message';
import { TableModule } from 'primeng/table';
import { TagModule } from 'primeng/tag';
import { TooltipModule } from 'primeng/tooltip';
import { ConfirmationService, MessageService } from 'primeng/api';
import { Api, DeviceToken, ago, dateTime, errorText } from '../api';

@Component({
  selector: 'app-tokens',
  imports: [FormsModule, ButtonModule, DialogModule, InputTextModule, MessageModule, TableModule, TagModule, TooltipModule],
  templateUrl: './tokens.html',
  styleUrl: './tokens.scss',
})
export class TokensPage {
  protected api = inject(Api);
  private toast = inject(MessageService);
  private confirm = inject(ConfirmationService);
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
      this.toast.add({ severity: 'error', summary: 'Llaves', detail: errorText(e), life: 6000 });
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
      this.toast.add({ severity: 'error', summary: 'No se pudo crear la llave', detail: errorText(e), life: 6000 });
    } finally {
      this.creating.set(false);
    }
  }

  async copy(text: string): Promise<void> {
    try {
      await navigator.clipboard.writeText(text);
      this.toast.add({ severity: 'success', summary: 'Llave copiada', life: 2000 });
    } catch {
      this.toast.add({ severity: 'warn', summary: 'Selecciónala y cópiala a mano', life: 4000 });
    }
  }

  closeCreated(): void { this.created.set(null); }

  revoke(t: DeviceToken): void {
    this.confirm.confirm({
      header: `Revocar «${t.name}»`,
      message: 'El equipo se desconecta al instante y necesitará una llave nueva.',
      icon: 'pi pi-exclamation-triangle',
      acceptLabel: 'Revocar',
      rejectLabel: 'Cancelar',
      acceptButtonProps: { severity: 'danger' },
      rejectButtonProps: { severity: 'secondary', outlined: true },
      accept: async () => {
        try {
          await this.api.revokeToken(t.id);
          this.toast.add({ severity: 'success', summary: `Llave «${t.name}» revocada`, life: 3000 });
          await Promise.all([this.load(), this.api.refreshDevices()]);
        } catch (e) {
          this.toast.add({ severity: 'error', summary: 'No se pudo revocar', detail: errorText(e), life: 6000 });
        }
      },
    });
  }
}
