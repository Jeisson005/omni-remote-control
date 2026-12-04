import { ApplicationConfig, provideBrowserGlobalErrorListeners } from '@angular/core';
import { provideHttpClient, withInterceptors } from '@angular/common/http';
import { provideRouter, withHashLocation } from '@angular/router';
import { provideTaiga } from '@taiga-ui/core';
import { routes } from './app.routes';
import { panelHeader } from './kit/ui';

export const appConfig: ApplicationConfig = {
  providers: [
    provideBrowserGlobalErrorListeners(),
    // Hash URLs (#/actividad): the server only serves files, no SPA fallback.
    provideRouter(routes, withHashLocation()),
    provideHttpClient(withInterceptors([panelHeader])),
    provideTaiga({ mode: 'dark' }),
  ],
};
