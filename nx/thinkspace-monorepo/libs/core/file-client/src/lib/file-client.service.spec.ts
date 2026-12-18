import { TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import {
  HttpTestingController,
  provideHttpClientTesting,
} from '@angular/common/http/testing';
import { Subject, firstValueFrom } from 'rxjs';
import { describe, beforeEach, afterEach, it, expect, vi } from 'vitest';
import {
  FILE_INDEX_BASE_URL,
  FileIndexClientService,
  buildCanonicalFsUri,
} from './file-client.service';
import { FileSuggestion } from './file-client.models';

describe('FileIndexClientService', () => {
  let service: FileIndexClientService;
  let httpMock: HttpTestingController;

  beforeEach(() => {
    TestBed.configureTestingModule({
      providers: [
        FileIndexClientService,
        provideHttpClient(),
        provideHttpClientTesting(),
      ],
    });

    service = TestBed.inject(FileIndexClientService);
    httpMock = TestBed.inject(HttpTestingController);
  });

  afterEach(() => {
    httpMock.verify();
    vi.useRealTimers();
  });

  it('short-circuits blank queries unless allowEmptyQuery is true and formats canonical fs:// URIs', async () => {
    const emptyRes = await firstValueFrom(service.searchFiles('   ', { scope: 'epic-nodes' }));
    expect(emptyRes).toEqual([]);
    httpMock.expectNone(() => true);

    expect(buildCanonicalFsUri('/main/sumerian/ur-3/death-of-ur-nammu.md')).toBe(
      'fs://main/sumerian/ur-3/death-of-ur-nammu.md'
    );

    const browsePromise = firstValueFrom(
      service.searchFiles('', { scope: 'epic-nodes', allowEmptyQuery: true, limit: 5 })
    );
    const req = httpMock.expectOne(
      (r) =>
        r.url === '/api/fileindex/v1/search' &&
        r.params.get('scope') === 'epic-nodes' &&
        r.params.get('q') === '' &&
        r.params.get('limit') === '5'
    );
    req.flush({
      scope: 'epic-nodes',
      query: '',
      suggestions: [
        {
          path: 'main/sumerian/ur-3/death-of-ur-nammu.md',
          title: 'The Death of Ur-Nammu',
          score: 1,
        },
      ],
    });

    const browseResults = await browsePromise;
    expect(browseResults).toEqual([
      {
        id: 'epic-nodes:main/sumerian/ur-3/death-of-ur-nammu.md',
        scope: 'epic-nodes',
        path: 'main/sumerian/ur-3/death-of-ur-nammu.md',
        uri: 'fs://main/sumerian/ur-3/death-of-ur-nammu.md',
        title: 'The Death of Ur-Nammu',
        score: 1,
      },
    ]);
  });

  it('queries /api/fileindex/v1/search for fuzzy matches and triggers POST /v1/sync', async () => {
    const searchPromise = firstValueFrom(
      service.searchFiles('the death of unama', { scope: 'epic-nodes', limit: 8 })
    );

    const req = httpMock.expectOne(
      (r) =>
        r.url === '/api/fileindex/v1/search' &&
        r.params.get('scope') === 'epic-nodes' &&
        r.params.get('q') === 'the death of unama' &&
        r.params.get('limit') === '8'
    );
    expect(req.request.method).toBe('GET');

    req.flush({
      scope: 'epic-nodes',
      query: 'the death of unama',
      suggestions: [
        {
          id: 'epic-nodes:main/sumerian/ur-3/death-of-ur-nammu.md',
          scope: 'epic-nodes',
          path: 'main/sumerian/ur-3/death-of-ur-nammu.md',
          uri: 'fs://main/sumerian/ur-3/death-of-ur-nammu.md',
          title: 'The Death of Ur-Nammu (Ur-Namma A)',
          description: 'main/sumerian/ur-3/death-of-ur-nammu.md — Royal elegy.',
          tags: ['ur-3', 'elegy'],
          score: 3.12,
        },
      ],
    });

    const results = await searchPromise;
    expect(results).toHaveLength(1);
    expect(results[0].uri).toBe('fs://main/sumerian/ur-3/death-of-ur-nammu.md');
    expect(results[0].tags).toEqual(['ur-3', 'elegy']);

    const syncPromise = firstValueFrom(service.syncScope('epic-nodes'));
    const syncReq = httpMock.expectOne(
      (r) => r.url === '/api/fileindex/v1/sync' && r.params.get('scope') === 'epic-nodes'
    );
    expect(syncReq.request.method).toBe('POST');
    syncReq.flush({ scope: 'epic-nodes', added: 1, updated: 0, removed: 0, unchanged: 4 });

    expect(await syncPromise).toEqual({
      scope: 'epic-nodes',
      added: 1,
      updated: 0,
      removed: 0,
      unchanged: 4,
    });
  });

  it('gracefully returns [] on HTTP error and honors custom FILE_INDEX_BASE_URL', async () => {
    const failPromise = firstValueFrom(
      service.searchFiles('gilgamesh', { scope: 'epic-nodes' })
    );
    httpMock
      .expectOne((r) => r.url === '/api/fileindex/v1/search')
      .error(new ProgressEvent('network error'));
    expect(await failPromise).toEqual([]);

    TestBed.resetTestingModule();
    TestBed.configureTestingModule({
      providers: [
        FileIndexClientService,
        provideHttpClient(),
        provideHttpClientTesting(),
        { provide: FILE_INDEX_BASE_URL, useValue: 'http://127.0.0.1:8092/' },
      ],
    });
    const customSvc = TestBed.inject(FileIndexClientService);
    const customHttp = TestBed.inject(HttpTestingController);

    const customPromise = firstValueFrom(customSvc.searchFiles('ur-nammu'));
    customHttp
      .expectOne((r) => r.url === 'http://127.0.0.1:8092/v1/search')
      .flush({ suggestions: [] });
    expect(await customPromise).toEqual([]);
    customHttp.verify();
  });

  it('debounces rapid keystrokes and cancels superseded requests in createAutocompleteStream', () => {
    vi.useFakeTimers();

    const query$ = new Subject<string>();
    const emissions: FileSuggestion[][] = [];
    const sub = service
      .createAutocompleteStream(query$, 150, { scope: 'epic-nodes' })
      .subscribe((list) => emissions.push(list));

    query$.next('death');
    vi.advanceTimersByTime(100);
    query$.next('death of');
    vi.advanceTimersByTime(150);

    const req1 = httpMock.expectOne((r) => r.params.get('q') === 'death of');

    query$.next('death of unama');
    vi.advanceTimersByTime(150);
    expect(req1.cancelled).toBe(true);

    const req2 = httpMock.expectOne((r) => r.params.get('q') === 'death of unama');
    req2.flush({
      scope: 'epic-nodes',
      suggestions: [
        {
          path: 'main/sumerian/ur-3/death-of-ur-nammu.md',
          uri: 'fs://main/sumerian/ur-3/death-of-ur-nammu.md',
          title: 'The Death of Ur-Nammu',
          score: 2.9,
        },
      ],
    });

    expect(emissions).toHaveLength(1);
    expect(emissions[0][0].title).toBe('The Death of Ur-Nammu');

    query$.next('   ');
    expect(emissions).toHaveLength(2);
    expect(emissions[1]).toEqual([]);

    sub.unsubscribe();
  });
});