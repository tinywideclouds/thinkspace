import { Injectable, inject } from '@angular/core';
import { HttpClient, HttpParams } from '@angular/common/http';
import { Observable, of, timer } from 'rxjs';
import {
  catchError,
  debounce,
  distinctUntilChanged,
  map,
  switchMap,
} from 'rxjs/operators';
import {
  MediaWikiPrefixSearchResponseDTO,
  MediaWikiQueryPageDTO,
  WikiSearchOptions,
  WikiSuggestion,
} from './wiki-client.models';

const DEFAULT_LANGUAGE = 'en';
const DEFAULT_LIMIT = 8;
const SAFE_LANG_REGEX = /^[a-z]{2,12}(?:-[a-z0-9]{2,12})?$/i;

function normalizeWikiLanguage(language = DEFAULT_LANGUAGE): string {
  const trimmed = language.trim();
  return SAFE_LANG_REGEX.test(trimmed) ? trimmed.toLowerCase() : DEFAULT_LANGUAGE;
}

/**
 * Builds a canonical Wikipedia article URL while preserving MediaWiki subpage slashes (`/`)
 * and namespace colons (`:`) instead of percent-encoding them.
 */
export function buildCanonicalWikipediaUrl(title: string, language = DEFAULT_LANGUAGE): string {
  const safeLang = normalizeWikiLanguage(language);
  const slug = title
    .trim()
    .replace(/\s+/g, '_')
    .split('/')
    .map((segment) => encodeURIComponent(segment).replace(/%3A/gi, ':'))
    .join('/');
  return `https://${safeLang}.wikipedia.org/wiki/${slug}`;
}

export function mapMediaWikiPagesToSuggestions(
  pages: MediaWikiQueryPageDTO[] | undefined,
  language = DEFAULT_LANGUAGE
): WikiSuggestion[] {
  if (!pages || pages.length === 0) {
    return [];
  }

  return [...pages]
    .filter((p) => Boolean(p && p.title && p.pageid > 0))
    .sort((a, b) => (a.index ?? Number.MAX_SAFE_INTEGER) - (b.index ?? Number.MAX_SAFE_INTEGER))
    .map((page) => {
      const canonicalUrl =
        page.canonicalurl ||
        page.fullurl ||
        buildCanonicalWikipediaUrl(page.title, language);
      const suggestion: WikiSuggestion = {
        pageId: page.pageid,
        title: page.title,
        url: canonicalUrl,
        retrievalUrl: canonicalUrl,
      };
      if (page.description?.trim()) {
        suggestion.description = page.description.trim();
      }
      if (page.thumbnail?.source) {
        suggestion.thumbnailUrl = page.thumbnail.source;
      }
      return suggestion;
    });
}

@Injectable({ providedIn: 'root' })
export class WikipediaClientService {
  private http = inject(HttpClient);

  /**
   * Queries Wikipedia's CORS-enabled Action API (`origin=*`) for article title completions.
   * Uses a simple GET with no custom headers so browsers never fire a CORS preflight request.
   */
  public searchTitles(
    rawQuery: string,
    options?: WikiSearchOptions
  ): Observable<WikiSuggestion[]> {
    const query = (rawQuery || '').trim();
    if (!query) {
      return of([]);
    }

    const lang = normalizeWikiLanguage(options?.language || DEFAULT_LANGUAGE);
    const limit = Math.max(1, Math.min(20, options?.limit ?? DEFAULT_LIMIT));

    const endpoint = `https://${lang}.wikipedia.org/w/api.php`;
    const params = new HttpParams()
      .set('action', 'query')
      .set('generator', 'prefixsearch')
      .set('gpssearch', query)
      .set('gpsnamespace', '0')
      .set('gpslimit', String(limit))
      .set('prop', 'pageimages|description|info')
      .set('inprop', 'url')
      .set('piprop', 'thumbnail')
      .set('pithumbsize', '80')
      .set('redirects', '1')
      .set('format', 'json')
      .set('formatversion', '2')
      .set('origin', '*');

    return this.http
      .get<MediaWikiPrefixSearchResponseDTO>(endpoint, { params })
      .pipe(
        map((resp) => mapMediaWikiPagesToSuggestions(resp?.query?.pages, lang)),
        catchError(() => of([]))
      );
  }

  /**
   * Wraps a query Observable with debounce on non-empty queries, immediate reset on empty input,
   * deduplication, and in-flight cancellation (`switchMap`).
   */
  public createAutocompleteStream(
    query$: Observable<string>,
    debounceMs = 180,
    options?: WikiSearchOptions
  ): Observable<WikiSuggestion[]> {
    return query$.pipe(
      map((q) => (q || '').trim()),
      debounce((q) => (q ? timer(debounceMs) : of(0))),
      distinctUntilChanged(),
      switchMap((q) => (q ? this.searchTitles(q, options) : of([])))
    );
  }
}