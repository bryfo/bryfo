/// <reference types="vite-plugin-pwa/client" />

export function loadRegisterSW() {
  return import('virtual:pwa-register');
}
