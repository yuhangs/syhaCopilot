// Global error logging — captures all runtime, render, and unhandled errors
// and sends them to the Go backend for persistent logging to syha-server.log

import { api } from './api';

const MAX_LOG_LEN = 2000;

function truncate(s: string): string {
  return s.length > MAX_LOG_LEN ? s.slice(0, MAX_LOG_LEN) + '...[truncated]' : s;
}

function formatStack(err: Error): string {
  const stack = err.stack || err.message || String(err);
  return truncate(stack);
}

/** Log an error to the backend log file. */
export function logError(source: string, err: unknown): void {
  const msg = err instanceof Error ? formatStack(err) : truncate(String(err));
  api.logError(source, msg);
}

/** Log a React ErrorBoundary error to backend. */
export function logReactError(err: Error, errorInfo: React.ErrorInfo): void {
  const info = `componentStack: ${truncate(errorInfo.componentStack || '')}`;
  api.logError('React.ErrorBoundary', `${formatStack(err)}\n${info}`);
}

/** Log a component render error. */
export function logRenderError(component: string, err: unknown): void {
  const msg = err instanceof Error ? formatStack(err) : truncate(String(err));
  api.logError(`Render:${component}`, msg);
}

/** Log a Promise rejection (unhandled). */
export function logUnhandledRejection(event: PromiseRejectionEvent): void {
  const msg = event.reason instanceof Error
    ? formatStack(event.reason)
    : truncate(String(event.reason));
  api.logError('UnhandledRejection', msg);
}

/** Log a catch{}'ed error from component calls. */
export function logCatch(component: string, err: unknown): void {
  const msg = err instanceof Error ? formatStack(err) : truncate(String(err));
  api.logError(`Catch:${component}`, msg);
}
