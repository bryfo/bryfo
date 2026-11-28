import { Component, type ErrorInfo, type ReactNode } from 'react';
import { ArrowsRotateRight, Copy, CopyCheck, TriangleExclamation } from '@gravity-ui/icons';
import { isStaleAssetError, reloadPageWithSwHandling } from '@/lib/pwa/webBuild';
import { i18n } from '@/shared/i18n';

interface ErrorBoundaryProps {
  children: ReactNode;
  variant?: 'fullscreen' | 'inline';
  resetKey?: string | number;
  onReset?: () => void;
}

interface ErrorBoundaryState {
  hasError: boolean;
  error: Error | null;
  errorInfo: ErrorInfo | null;
  copied: boolean;
}

function tr(key: string, fallback: string): string {
  try {
    if (i18n.isInitialized) {
      return i18n.t(key, { defaultValue: fallback });
    }
  } catch {
    // Fallback if i18n fails to resolve during top-level render errors
  }
  return fallback;
}

export class ErrorBoundary extends Component<ErrorBoundaryProps, ErrorBoundaryState> {
  constructor(props: ErrorBoundaryProps) {
    super(props);
    this.state = {
      hasError: false,
      error: null,
      errorInfo: null,
      copied: false,
    };
  }

  static getDerivedStateFromError(error: Error): Partial<ErrorBoundaryState> {
    return { hasError: true, error };
  }

  componentDidCatch(error: Error, errorInfo: ErrorInfo): void {
    this.setState({ errorInfo });
    // Keep console trace for diagnostics without exposing secrets
    console.error('[Bryfo ErrorBoundary]', error, errorInfo);
  }

  componentDidUpdate(prevProps: ErrorBoundaryProps): void {
    if (this.state.hasError && prevProps.resetKey !== this.props.resetKey) {
      this.setState({
        hasError: false,
        error: null,
        errorInfo: null,
        copied: false,
      });
    }
  }

  private handleReset = () => {
    this.setState({
      hasError: false,
      error: null,
      errorInfo: null,
      copied: false,
    });
    this.props.onReset?.();
  };

  private handleReload = () => {
    if (isStaleAssetError(this.state.error)) {
      void reloadPageWithSwHandling();
      return;
    }
    window.location.reload();
  };

  private handleCopy = async () => {
    const { error, errorInfo } = this.state;
    const text = [
      `Error: ${error?.name ?? 'Error'}: ${error?.message ?? 'Unknown error'}`,
      error?.stack ? `\nStack:\n${error.stack}` : '',
      errorInfo?.componentStack ? `\nComponent Stack:${errorInfo.componentStack}` : '',
    ]
      .filter(Boolean)
      .join('\n');
    try {
      await navigator.clipboard.writeText(text);
      this.setState({ copied: true });
      window.setTimeout(() => this.setState({ copied: false }), 2000);
    } catch {
      // Clipboard may be unavailable in restricted contexts
    }
  };

  render(): ReactNode {
    if (!this.state.hasError) {
      return this.props.children;
    }

    const { error, errorInfo, copied } = this.state;
    const isInline = this.props.variant === 'inline';
    const staleAsset = isStaleAssetError(error);
    const message = error?.message || tr('mail:errorBoundary.unknownError', 'Unexpected rendering error');

    const cardNode = (
      <div
        role={isInline ? 'alert' : undefined}
        className={
          isInline
            ? 'w-full rounded-2xl border border-border bg-surface p-5 text-foreground shadow-xs'
            : 'w-full max-w-lg rounded-2xl border border-border bg-surface p-6 shadow-surface'
        }
      >
        <div className="flex items-start gap-3.5">
          <div className="flex size-11 shrink-0 items-center justify-center rounded-2xl bg-danger/15 text-danger">
            <TriangleExclamation className="size-5" />
          </div>
          <div className="min-w-0 flex-1 space-y-1">
            {isInline ? (
              <h3 className="text-sm font-semibold text-foreground">
                {staleAsset
                  ? tr('common:pwa.staleAssets.title', 'Bryfo was updated. Please reload')
                  : tr('mail:errorBoundary.title', 'Something went wrong')}
              </h3>
            ) : (
              <h1 className="text-base font-semibold text-foreground">
                {staleAsset
                  ? tr('common:pwa.staleAssets.title', 'Bryfo was updated. Please reload')
                  : tr('mail:errorBoundary.title', 'Something went wrong')}
              </h1>
            )}
            <p className="text-xs leading-relaxed text-muted">
              {staleAsset
                ? tr(
                    'common:pwa.staleAssets.body',
                    'This page is still using files from a previous version. Reload the page to load the new version.',
                  )
                : tr(
                    'mail:errorBoundary.description',
                    'An unexpected rendering error occurred and has been isolated. Your emails and drafts are safe. You can try recovering or reloading the page.',
                  )}
            </p>
          </div>
        </div>

        <details className="mt-4 rounded-xl border border-border bg-background/70 p-3 text-xs">
          <summary className="cursor-pointer select-none font-medium text-muted hover:text-foreground">
            {tr('mail:errorBoundary.detailsSummary', 'View error details')}
          </summary>
          <div className="mt-2.5 space-y-2">
            <div className="flex items-center justify-between gap-2">
              <span className="font-mono text-[11px] font-medium text-danger break-all">
                {message}
              </span>
              <button
                type="button"
                onClick={() => void this.handleCopy()}
                className="inline-flex shrink-0 cursor-pointer items-center gap-1 rounded-lg border border-border bg-surface px-2 py-1 text-[11px] text-muted transition-colors hover:text-foreground"
              >
                {copied ? <CopyCheck className="size-3 text-success" /> : <Copy className="size-3" />}
                {copied
                  ? tr('mail:errorBoundary.copied', 'Copied')
                  : tr('mail:errorBoundary.copy', 'Copy')}
              </button>
            </div>
            {(error?.stack || errorInfo?.componentStack) && (
              <pre className="max-h-48 overflow-auto rounded-lg bg-surface p-2.5 font-mono text-[10px] leading-relaxed whitespace-pre-wrap break-all text-muted">
                {error?.stack || errorInfo?.componentStack}
              </pre>
            )}
          </div>
        </details>

        <div className="mt-5 flex flex-wrap items-center justify-end gap-2">
          <button
            type="button"
            onClick={this.handleReset}
            className="inline-flex cursor-pointer items-center gap-1.5 rounded-xl border border-border bg-default/60 px-3.5 py-2 text-xs font-medium text-foreground transition-colors hover:bg-default"
          >
            {tr('mail:errorBoundary.recover', 'Try recovering')}
          </button>
          <button
            type="button"
            onClick={this.handleReload}
            className="inline-flex cursor-pointer items-center gap-1.5 rounded-xl bg-accent px-3.5 py-2 text-xs font-medium text-accent-foreground transition-opacity hover:opacity-90"
          >
            <ArrowsRotateRight className="size-3.5" />
            {tr('mail:errorBoundary.reload', 'Reload page')}
          </button>
        </div>
      </div>
    );

    if (isInline) {
      return cardNode;
    }

    return (
      <div className="flex min-h-dvh w-full items-center justify-center bg-background p-4 text-foreground">
        {cardNode}
      </div>
    );
  }
}
