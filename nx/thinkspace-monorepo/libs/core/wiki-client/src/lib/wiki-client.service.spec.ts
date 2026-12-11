import { TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import {
  HttpTestingController,
  provideHttpClientTesting,
} from '@angular/common/http/testing';
import { Subject, firstValueFrom } from 'rxjs';
import { describe, beforeEach, afterEach, it, expect, vi } from 'vitest';
import {
  WikipediaClientService,
  buildCanonicalWikipediaUrl,
} from './wiki-client.service';
import { WikiSuggestion } from './wiki-client.models';

describe('WikipediaClientService', () => {
  let service: WikipediaClientService;
  let httpMock: HttpTestingController;

  beforeEach(() => {
    TestBed.configureTestingModule({
      providers: [
        WikipediaClientService,
        provideHttpClient(),
        provideHttpClientTesting(),
      ],
    });

    service = TestBed.inject(WikipediaClientService);
    httpMock = TestBed.inject(HttpTestingController);
  });

  afterEach(() => {
    httpMock.verify();
    vi.useRealTimers();
  });

  it('short-circuits blank queries and preserves slashes and colons in canonical Wikipedia URLs', async () => {
    const res = await firstValueFrom(service.searchTitles('   '));
    expect(res).toEqual([]);
    httpMock.expectNone(() => true);

    expect(buildCanonicalWikipediaUrl('AC/DC', 'en')).toBe(
      'https://en.wikipedia.org/wiki/AC/DC'
    );
    expect(buildCanonicalWikipediaUrl('Portal:Ancient Near East', 'en')).toBe(
      'https://en.wikipedia.org/wiki/Portal:Ancient_Near_East'
    );
  });

  it('queries Wikipedia Action API with origin=*, populates canonical url & retrievalUrl, and sorts by index', async () => {
    const promise = firstValueFrom(service.searchTitles('the epic of', { limit: 5 }));

    const req = httpMock.expectOne(
      (r) =>
        r.url === 'https://en.wikipedia.org/w/api.php' &&
        r.params.get('generator') === 'prefixsearch' &&
        r.params.get('gpssearch') === 'the epic of' &&
        r.params.get('gpslimit') === '5' &&
        r.params.get('origin') === '*'
    );
    expect(req.request.method).toBe('GET');

    req.flush({
      query: {
        pages: [
          {
            pageid: 202,
            title: 'The Epic of Manas',
            index: 2,
            description: 'Traditional epic poem of the Kyrgyz people',
          },
          {
            pageid: 101,
            title: 'Epic of Gilgamesh',
            index: 1,
            canonicalurl: 'https://en.wikipedia.org/wiki/Epic_of_Gilgamesh',
            description: 'Epic poem from ancient Mesopotamia',
            thumbnail: {
              source: 'https://upload.wikimedia.org/gilgamesh.jpg',
              width: 80,
              height: 80,
            },
          },
        ],
      },
    });

    const manasUrl = buildCanonicalWikipediaUrl('The Epic of Manas', 'en');
    const results = await promise;
    expect(results).toEqual([
      {
        pageId: 101,
        title: 'Epic of Gilgamesh',
        description: 'Epic poem from ancient Mesopotamia',
        url: 'https://en.wikipedia.org/wiki/Epic_of_Gilgamesh',
        retrievalUrl: 'https://en.wikipedia.org/wiki/Epic_of_Gilgamesh',
        thumbnailUrl: 'https://upload.wikimedia.org/gilgamesh.jpg',
      },
      {
        pageId: 202,
        title: 'The Epic of Manas',
        description: 'Traditional epic poem of the Kyrgyz people',
        url: manasUrl,
        retrievalUrl: manasUrl,
      },
    ]);
  });

  it('gracefully returns [] on network/HTTP error', async () => {
    const promise = firstValueFrom(service.searchTitles('gilgamesh'));

    const req = httpMock.expectOne((r) => r.url === 'https://en.wikipedia.org/w/api.php');
    req.error(new ProgressEvent('network error'));

    const results = await promise;
    expect(results).toEqual([]);
  });

  it('debounces rapid keystrokes, cancels superseded requests, and clears immediately on empty string', () => {
    vi.useFakeTimers();

    const query$ = new Subject<string>();
    const emissions: WikiSuggestion[][] = [];
    const sub = service.createAutocompleteStream(query$, 150).subscribe((list) => {
      emissions.push(list);
    });

    query$.next('the ep');
    vi.advanceTimersByTime(100);
    query$.next('the epic of');
    vi.advanceTimersByTime(150);

    const req1 = httpMock.expectOne(
      (r) => r.params.get('gpssearch') === 'the epic of'
    );

    query$.next('the epic of gil');
    vi.advanceTimersByTime(150);
    expect(req1.cancelled).toBe(true);

    const req2 = httpMock.expectOne(
      (r) => r.params.get('gpssearch') === 'the epic of gil'
    );
    req2.flush({
      query: {
        pages: [
          {
            pageid: 101,
            title: 'Epic of Gilgamesh',
            index: 1,
            canonicalurl: 'https://en.wikipedia.org/wiki/Epic_of_Gilgamesh',
          },
        ],
      },
    });

    expect(emissions).toHaveLength(1);
    expect(emissions[0][0].title).toBe('Epic of Gilgamesh');

    // Clearing input emits [] synchronously (0ms wait) without firing HTTP
    query$.next('   ');
    expect(emissions).toHaveLength(2);
    expect(emissions[1]).toEqual([]);

    sub.unsubscribe();
  });
});