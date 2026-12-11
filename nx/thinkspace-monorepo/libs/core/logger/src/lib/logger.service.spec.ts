import { TestBed } from '@angular/core/testing';
import { describe, beforeEach, afterEach, it, expect, vi } from 'vitest';
import { LOGGER_CONFIG, LoggerService } from './logger.service';

describe('LoggerService', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  describe('development mode (default)', () => {
    let logger: LoggerService;

    beforeEach(() => {
      TestBed.configureTestingModule({
        providers: [LoggerService],
      });
      logger = TestBed.inject(LoggerService);
    });

    it('emits debug, info, success, warn, and error logs without trailing empty strings', () => {
      const debugSpy = vi.spyOn(console, 'debug').mockImplementation(() => undefined);
      const infoSpy = vi.spyOn(console, 'info').mockImplementation(() => undefined);
      const logSpy = vi.spyOn(console, 'log').mockImplementation(() => undefined);
      const warnSpy = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
      const errorSpy = vi.spyOn(console, 'error').mockImplementation(() => undefined);

      logger.debug('GraphStore', 'Evicting blocks', { count: 12 });
      logger.info('Transport', 'Connected');
      logger.success('Workbench', 'Snapshot ready');
      logger.warn('Facade', 'Unknown field');
      logger.error('Connection', 'Socket closed');

      expect(debugSpy).toHaveBeenCalledWith('🔍 [GraphStore] Evicting blocks', { count: 12 });
      expect(infoSpy).toHaveBeenCalledWith('ℹ️ [Transport] Connected');
      expect(logSpy).toHaveBeenCalledWith('✅ [Workbench] Snapshot ready');
      expect(warnSpy).toHaveBeenCalledWith('⚠️ [Facade] Unknown field');
      expect(errorSpy).toHaveBeenCalledWith('🚨 [Connection] Socket closed');

      const errObj = new Error('boom');
      logger.error('Connection', 'Fatal failure', errObj);
      expect(errorSpy).toHaveBeenLastCalledWith('🚨 [Connection] Fatal failure', errObj);
    });
  });

  describe('production mode (isProd: true)', () => {
    let logger: LoggerService;

    beforeEach(() => {
      TestBed.configureTestingModule({
        providers: [
          LoggerService,
          { provide: LOGGER_CONFIG, useValue: { isProd: true } },
        ],
      });
      logger = TestBed.inject(LoggerService);
    });

    it('suppresses debug, info, and success while retaining warn and error', () => {
      const debugSpy = vi.spyOn(console, 'debug').mockImplementation(() => undefined);
      const infoSpy = vi.spyOn(console, 'info').mockImplementation(() => undefined);
      const logSpy = vi.spyOn(console, 'log').mockImplementation(() => undefined);
      const warnSpy = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
      const errorSpy = vi.spyOn(console, 'error').mockImplementation(() => undefined);

      logger.debug('Ctx', 'Hidden');
      logger.info('Ctx', 'Hidden');
      logger.success('Ctx', 'Hidden');
      logger.warn('Ctx', 'Shown warning');
      logger.error('Ctx', 'Shown error', 0);

      expect(debugSpy).not.toHaveBeenCalled();
      expect(infoSpy).not.toHaveBeenCalled();
      expect(logSpy).not.toHaveBeenCalled();
      expect(warnSpy).toHaveBeenCalledWith('⚠️ [Ctx] Shown warning');
      expect(errorSpy).toHaveBeenCalledWith('🚨 [Ctx] Shown error', 0);
    });
  });
});