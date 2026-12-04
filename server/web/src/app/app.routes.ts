import { Routes } from '@angular/router';

export const routes: Routes = [
  { path: '', pathMatch: 'full', redirectTo: 'equipos' },
  { path: 'equipos', loadComponent: () => import('./pages/devices').then((m) => m.DevicesPage), title: 'Equipos · Omni' },
  { path: 'actividad', loadComponent: () => import('./pages/activity').then((m) => m.ActivityPage), title: 'Actividad · Omni' },
  { path: 'llaves', loadComponent: () => import('./pages/tokens').then((m) => m.TokensPage), title: 'Llaves · Omni' },
  { path: '**', redirectTo: 'equipos' },
];
