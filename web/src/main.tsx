/// <reference types="vite-plugin-pwa/client" />
import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { BrowserRouter } from 'react-router';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { Toast } from '@heroui/react';
import { domMax, LazyMotion } from 'motion/react';
import '@/shared/i18n';
import { ThemeProvider } from '@/lib/theme';
import { installPreloadErrorHandler } from '@/lib/pwa/webBuild';
import { AppRouter } from '@/app/AppRouter';
import { ErrorBoundary } from '@/components/ErrorBoundary';
import '@/styles/index.css';

installPreloadErrorHandler();

const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      staleTime: 15_000,
      refetchOnWindowFocus: false,
    },
  },
});

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <ErrorBoundary>
      <ThemeProvider>
        <LazyMotion features={domMax}>
          <QueryClientProvider client={queryClient}>
            <BrowserRouter>
              <Toast.Provider placement="top" />
              <ErrorBoundary>
                <AppRouter />
              </ErrorBoundary>
            </BrowserRouter>
          </QueryClientProvider>
        </LazyMotion>
      </ThemeProvider>
    </ErrorBoundary>
  </StrictMode>,
);
