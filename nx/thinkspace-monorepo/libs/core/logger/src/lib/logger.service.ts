import { Injectable, InjectionToken, inject, isDevMode } from '@angular/core';

export type LogLevel = 'debug' | 'info' | 'warn' | 'error' | 'silent';

export interface LoggerConfig {
  /** Overrides Angular's `isDevMode()` detection when explicitly provided */
  isProd?: boolean;
  minLevel?: LogLevel;
}

export const LOGGER_CONFIG = new InjectionToken<LoggerConfig>('LOGGER_CONFIG');

const LEVEL_PRIORITY: Record<LogLevel, number> = {
  debug: 10,
  info: 20,
  warn: 30,
  error: 40,
  silent: 100,
};

@Injectable({ providedIn: 'root' })
export class LoggerService {
  private readonly config = inject(LOGGER_CONFIG, { optional: true });
  private readonly isProd = this.config?.isProd ?? !isDevMode();
  private readonly minPriority =
    LEVEL_PRIORITY[this.config?.minLevel ?? (this.isProd ? 'warn' : 'debug')];

  private shouldLog(level: LogLevel): boolean {
    return LEVEL_PRIORITY[level] >= this.minPriority;
  }

  public debug(context: string, message: string, ...args: unknown[]): void {
    if (!this.shouldLog('debug')) return;
    console.debug(`🔍 [${context}] ${message}`, ...args);
  }

  public info(context: string, message: string, ...args: unknown[]): void {
    if (!this.shouldLog('info')) return;
    console.info(`ℹ️ [${context}] ${message}`, ...args);
  }

  public success(context: string, message: string, ...args: unknown[]): void {
    if (!this.shouldLog('info')) return;
    console.log(`✅ [${context}] ${message}`, ...args);
  }

  public warn(context: string, message: string, ...args: unknown[]): void {
    if (!this.shouldLog('warn')) return;
    console.warn(`⚠️ [${context}] ${message}`, ...args);
  }

  public error(context: string, message: string, ...args: unknown[]): void {
    if (!this.shouldLog('error')) return;
    // Flat output explicitly avoids console.group() DOM/stream corruption
    console.error(`🚨 [${context}] ${message}`, ...args);
  }
}