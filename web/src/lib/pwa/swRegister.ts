/// <reference types="vite-plugin-pwa/client" />
import type { RegisterSWOptions } from 'virtual:pwa-register';

export type BryfoRegisterSWOptions = RegisterSWOptions & {
  /** Override vite-plugin-pwa's default window.location.reload() on Workbox 'controlling' events. */
  onNeedReload?: () => void;
};

export interface RegisterSWModule {
  registerSW: (options?: BryfoRegisterSWOptions) => (reloadPage?: boolean) => Promise<void>;
}

export function loadRegisterSW(): Promise<RegisterSWModule> {
  return import('virtual:pwa-register') as Promise<RegisterSWModule>;
}
