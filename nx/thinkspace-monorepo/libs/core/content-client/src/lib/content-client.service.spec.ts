import { TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import {
  HttpTestingController,
  provideHttpClientTesting,
} from '@angular/common/http/testing';
import { firstValueFrom } from 'rxjs';
import { describe, beforeEach, afterEach, it, expect } from 'vitest';
import {
  CONTENT_API_BASE_URL,
  ContentClientService,
} from './content-client.service';

describe('ContentClientService', () => {
  let service: ContentClientService;
  let httpMock: HttpTestingController;

  beforeEach(() => {
    TestBed.configureTestingModule({
      providers: [
        ContentClientService,
        provideHttpClient(),
        provideHttpClientTesting(),
      ],
    });
    service = TestBed.inject(ContentClientService);
    httpMock = TestBed.inject(HttpTestingController);
  });

  afterEach(() => {
    httpMock.verify();
  });

  it('short-circuits blank queries unless allowEmptyQuery is true and searches /api/content/v1/search', async () => {
    expect(await firstValueFrom(service.searchContent('   '))).toEqual([]);
    httpMock.expectNone(() => true);

    const searchPromise = firstValueFrom(
      service.searchContent('frankenstein', {
        source: 'gutenberg',
        language: 'en',
        limit: 8,
      })
    );

    const req = httpMock.expectOne(
      (r) =>
        r.url === '/api/content/v1/search' &&
        r.params.get('source') === 'gutenberg' &&
        r.params.get('q') === 'frankenstein' &&
        r.params.get('lang') === 'en' &&
        r.params.get('limit') === '8'
    );
    expect(req.request.method).toBe('GET');
    req.flush({
      source: 'gutenberg',
      query: 'frankenstein',
      suggestions: [
        {
          source: 'gutenberg',
          id: '84',
          uri: 'gutenberg://84',
          sourceUrl: 'https://www.gutenberg.org/ebooks/84',
          title: 'Frankenstein; Or, The Modern Prometheus',
          subtitle: 'Shelley, Mary Wollstonecraft, 1797-1851',
          languages: ['en'],
          score: 29.0,
        },
      ],
    });

    const hits = await searchPromise;
    expect(hits).toEqual([
      {
        source: 'gutenberg',
        id: '84',
        uri: 'gutenberg://84',
        sourceUrl: 'https://www.gutenberg.org/ebooks/84',
        title: 'Frankenstein; Or, The Modern Prometheus',
        subtitle: 'Shelley, Mary Wollstonecraft, 1797-1851',
        languages: ['en'],
        score: 29.0,
      },
    ]);
  });

  it('inspects URIs via /api/content/v1/inspect and parses oversized warnings + sections', async () => {
    expect(await firstValueFrom(service.inspectUri('  '))).toBeNull();

    const inspectPromise = firstValueFrom(service.inspectUri('gutenberg://84'));
    const req = httpMock.expectOne(
      (r) =>
        r.url === '/api/content/v1/inspect' &&
        r.params.get('uri') === 'gutenberg://84'
    );
    req.flush({
      source: 'gutenberg',
      uri: 'gutenberg://84.md',
      tocUri: 'gutenberg://84.md#toc',
      fullUri: 'gutenberg://84.md#full',
      sourceUrl: 'https://www.gutenberg.org/ebooks/84',
      title: 'Frankenstein; Or, The Modern Prometheus',
      authors: ['Shelley, Mary Wollstonecraft'],
      totalBytes: 420000,
      estimatedTokens: 105000,
      softMaxTokens: 25000,
      oversized: true,
      warning: 'Book exceeds 25000 tokens. Choose a section, #toc, or #full.',
      sections: [
        {
          id: 'letter-1',
          heading: 'Letter 1',
          level: 2,
          bytes: 5400,
          estimatedTokens: 1350,
          uri: 'gutenberg://84.md#letter-1',
        },
      ],
    });

    const insp = await inspectPromise;
    expect(insp?.oversized).toBe(true);
    expect(insp?.estimatedTokens).toBe(105000);
    expect(insp?.sections).toHaveLength(1);
    expect(insp?.sections[0].uri).toBe('gutenberg://84.md#letter-1');
  });

  it('toggles Research Mode, discovers topics, and degrades safely on HTTP errors', async () => {
    const modePromise = firstValueFrom(service.setResearchMode(true));
    const putReq = httpMock.expectOne('/api/content/v1/research-mode');
    expect(putReq.request.method).toBe('PUT');
    expect(putReq.request.body).toEqual({ enabled: true });
    putReq.flush({ enabled: true });
    expect(await modePromise).toBe(true);

    const discPromise = firstValueFrom(
      service.discoverByTopics(['epic poetry', 'mesopotamia'], { language: 'en', limit: 5 })
    );
    const discReq = httpMock.expectOne(
      (r) =>
        r.url === '/api/content/v1/discover' &&
        r.params.get('topics') === 'epic poetry,mesopotamia' &&
        r.params.get('lang') === 'en' &&
        r.params.get('limit') === '5'
    );
    discReq.flush({
      researchMode: true,
      suggestions: [
        {
          id: '11000',
          uri: 'gutenberg://11000',
          sourceUrl: 'https://www.gutenberg.org/ebooks/11000',
          title: 'Babylonian Epics',
          score: 8.5,
        },
      ],
    });
    expect((await discPromise)[0].id).toBe('11000');

    const failPromise = firstValueFrom(service.inspectUri('gutenberg://999999'));
    httpMock
      .expectOne((r) => r.url === '/api/content/v1/inspect')
      .error(new ProgressEvent('network error'));
    expect(await failPromise).toBeNull();

    TestBed.resetTestingModule();
    TestBed.configureTestingModule({
      providers: [
        ContentClientService,
        provideHttpClient(),
        provideHttpClientTesting(),
        { provide: CONTENT_API_BASE_URL, useValue: 'http://127.0.0.1:8095/' },
      ],
    });
    const customSvc = TestBed.inject(ContentClientService);
    const customHttp = TestBed.inject(HttpTestingController);
    const p = firstValueFrom(customSvc.getResearchMode());
    customHttp.expectOne('http://127.0.0.1:8095/v1/research-mode').flush({ enabled: false });
    expect(await p).toBe(false);
    customHttp.verify();
  });
});