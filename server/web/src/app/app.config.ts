import { ApplicationConfig, provideBrowserGlobalErrorListeners } from '@angular/core';
import { HttpInterceptorFn, provideHttpClient, withInterceptors } from '@angular/common/http';
import { provideRouter, withHashLocation } from '@angular/router';
import { definePreset } from '@primeuix/themes';
import Aura from '@primeuix/themes/aura';
import { providePrimeNG } from 'primeng/config';
import { ConfirmationService, MessageService } from 'primeng/api';
import { routes } from './app.routes';

// Panel writes must carry this header: the server rejects them otherwise
// (CSRF guard, since the browser sends the nginx Basic password by itself).
const panelHeader: HttpInterceptorFn = (req, next) =>
  next(req.clone({ setHeaders: { 'X-Omni-Panel': '1' } }));

const OmniPreset = definePreset(Aura, {
  semantic: {
    primary: {
      50: '{teal.50}', 100: '{teal.100}', 200: '{teal.200}', 300: '{teal.300}', 400: '{teal.400}',
      500: '{teal.500}', 600: '{teal.600}', 700: '{teal.700}', 800: '{teal.800}', 900: '{teal.900}', 950: '{teal.950}',
    },
  },
});

export const appConfig: ApplicationConfig = {
  providers: [
    provideBrowserGlobalErrorListeners(),
    // Hash URLs (#/actividad): the Go server only serves files, no SPA fallback.
    provideRouter(routes, withHashLocation()),
    provideHttpClient(withInterceptors([panelHeader])),
    providePrimeNG({ theme: { preset: OmniPreset, options: { darkModeSelector: '.app-dark' } } }),
    MessageService,
    ConfirmationService,
  ],
};
