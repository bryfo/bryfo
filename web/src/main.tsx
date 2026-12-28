/// <reference types="vite-plugin-pwa/client" />
import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { BrowserRouter } from 'react-router';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { Toast } from '@heroui/react';
import { LazyMotion } from 'motion/react';
import { initI18n } from '@/shared/i18n';
import { ThemeProvider } from '@/lib/theme';
import { installPreloadErrorHandler } from '@/lib/pwa/webBuild';
import { AppRouter } from '@/app/AppRouter';
import { ErrorBoundary } from '@/components/ErrorBoundary';
import '@/styles/index.css';

installPreloadErrorHandler();

const loadMotionFeatures = () => import('@/lib/motionFeatures').then((m) => m.default);

const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      staleTime: 15_000,
      refetchOnWindowFocus: false,
    },
  },
});

const rootEl = document.getElementById('root')!;

void initI18n().then(() => {
  createRoot(rootEl).render(
    <StrictMode>
      <ErrorBoundary>
        <ThemeProvider>
          <LazyMotion features={loadMotionFeatures}>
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
});
