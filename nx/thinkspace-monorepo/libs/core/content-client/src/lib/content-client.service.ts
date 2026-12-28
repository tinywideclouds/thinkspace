import { Injectable, InjectionToken, inject } from '@angular/core';
import { HttpClient, HttpParams } from '@angular/common/http';
import { Observable, of } from 'rxjs';
import { catchError, map } from 'rxjs/operators';
import {
  ContentDiscoverResponseDTO,
  ContentInspection,
  ContentSearchOptions,
  ContentSearchResponseDTO,
  ContentSectionOption,
  ContentSuggestion,
} from './content-client.models';

export const DEFAULT_CONTENT_API_BASE_URL = '/api/content';
const DEFAULT_LIMIT = 8;
const MAX_LIMIT = 25;

export const CONTENT_API_BASE_URL = new InjectionToken<string>('CONTENT_API_BASE_URL', {
  providedIn: 'root',
  factory: () => DEFAULT_CONTENT_API_BASE_URL,
});

function normalizeBaseUrl(rawBaseUrl: string): string {
  const trimmed = (rawBaseUrl || '').trim().replace(/\/+$/, '');
  return trimmed || DEFAULT_CONTENT_API_BASE_URL;
}

export function mapContentDtosToSuggestions(
  dtos: ContentSearchResponseDTO['suggestions'],
  fallbackSource = 'gutenberg'
): ContentSuggestion[] {
  if (!Array.isArray(dtos) || dtos.length === 0) {
    return [];
  }

  const out: ContentSuggestion[] = [];
  for (const dto of dtos) {
    const uri = (dto?.uri || '').trim();
    const title = (dto?.title || '').trim();
    if (!uri || !title) {
      continue;
    }
    const source = (dto?.source || fallbackSource || 'gutenberg').trim();
    const id = (dto?.id || '').trim() || uri;
    const sourceUrl = (dto?.sourceUrl || '').trim() || uri;

    out.push({
      source,
      id,
      uri,
      sourceUrl,
      title,
      ...(dto?.subtitle?.trim() ? { subtitle: dto.subtitle.trim() } : {}),
      ...(Array.isArray(dto?.languages) && dto.languages.length > 0
        ? { languages: dto.languages.filter(Boolean) }
        : {}),
      score: typeof dto?.score === 'number' ? dto.score : 0,
    });
  }
  return out;
}

export function parseContentInspection(raw: unknown): ContentInspection | null {
  if (!raw || typeof raw !== 'object') {
    return null;
  }
  const obj = raw as Record<string, unknown>;
  const uri = typeof obj['uri'] === 'string' ? obj['uri'].trim() : '';
  const title = typeof obj['title'] === 'string' ? obj['title'].trim() : '';
  if (!uri || !title) {
    return null;
  }

  const rawSections = Array.isArray(obj['sections']) ? obj['sections'] : [];
  const sections: ContentSectionOption[] = rawSections
    .filter((s): s is Record<string, unknown> => Boolean(s && typeof s === 'object'))
    .map((s) => ({
      id: typeof s['id'] === 'string' ? s['id'].trim() : '',
      heading: typeof s['heading'] === 'string' ? s['heading'].trim() : '',
      level: typeof s['level'] === 'number' ? s['level'] : 2,
      bytes: typeof s['bytes'] === 'number' ? s['bytes'] : 0,
      estimatedTokens:
        typeof s['estimatedTokens'] === 'number' ? s['estimatedTokens'] : 0,
      uri: typeof s['uri'] === 'string' ? s['uri'].trim() : '',
    }))
    .filter((s) => Boolean(s.id && s.uri));

  return {
    source: typeof obj['source'] === 'string' ? obj['source'].trim() : 'gutenberg',
    uri,
    tocUri: typeof obj['tocUri'] === 'string' ? obj['tocUri'].trim() : `${uri}#toc`,
    fullUri: typeof obj['fullUri'] === 'string' ? obj['fullUri'].trim() : `${uri}#full`,
    sourceUrl: typeof obj['sourceUrl'] === 'string' ? obj['sourceUrl'].trim() : uri,
    title,
    ...(Array.isArray(obj['authors'])
      ? { authors: obj['authors'].filter((a): a is string => typeof a === 'string') }
      : {}),
    ...(Array.isArray(obj['languages'])
      ? { languages: obj['languages'].filter((l): l is string => typeof l === 'string') }
      : {}),
    ...(typeof obj['license'] === 'string' && obj['license'].trim()
      ? { license: obj['license'].trim() }
      : {}),
    totalBytes: typeof obj['totalBytes'] === 'number' ? obj['totalBytes'] : 0,
    estimatedTokens:
      typeof obj['estimatedTokens'] === 'number' ? obj['estimatedTokens'] : 0,
    softMaxTokens:
      typeof obj['softMaxTokens'] === 'number' ? obj['softMaxTokens'] : 25000,
    oversized: Boolean(obj['oversized']),
    ...(typeof obj['warning'] === 'string' && obj['warning'].trim()
      ? { warning: obj['warning'].trim() }
      : {}),
    sections,
  };
}

@Injectable({ providedIn: 'root' })
export class ContentClientService {
  private http = inject(HttpClient);
  private baseUrl = normalizeBaseUrl(inject(CONTENT_API_BASE_URL));

  public searchContent(
    rawQuery: string,
    options?: ContentSearchOptions
  ): Observable<ContentSuggestion[]> {
    const query = (rawQuery || '').trim();
    const allowEmpty = options?.allowEmptyQuery ?? false;
    if (!query && !allowEmpty) {
      return of([]);
    }

    const source = (options?.source || 'gutenberg').trim();
    const limit = Math.max(1, Math.min(MAX_LIMIT, options?.limit ?? DEFAULT_LIMIT));

    let params = new HttpParams()
      .set('source', source)
      .set('q', query)
      .set('limit', String(limit));

    if (options?.language?.trim()) {
      params = params.set('lang', options.language.trim());
    }

    return this.http
      .get<ContentSearchResponseDTO>(`${this.baseUrl}/v1/search`, { params })
      .pipe(
        map((resp) => mapContentDtosToSuggestions(resp?.suggestions, resp?.source || source)),
        catchError(() => of([]))
      );
  }

  public inspectUri(rawUri: string): Observable<ContentInspection | null> {
    const uri = (rawUri || '').trim();
    if (!uri) {
      return of(null);
    }
    const params = new HttpParams().set('uri', uri);
    return this.http
      .get<unknown>(`${this.baseUrl}/v1/inspect`, { params })
      .pipe(
        map((raw) => parseContentInspection(raw)),
        catchError(() => of(null))
      );
  }

  public getResearchMode(): Observable<boolean> {
    return this.http
      .get<{ enabled?: boolean }>(`${this.baseUrl}/v1/research-mode`)
      .pipe(
        map((res) => Boolean(res?.enabled)),
        catchError(() => of(false))
      );
  }

  public setResearchMode(enabled: boolean): Observable<boolean> {
    return this.http
      .put<{ enabled?: boolean }>(`${this.baseUrl}/v1/research-mode`, { enabled })
      .pipe(
        map((res) => Boolean(res?.enabled)),
        catchError(() => of(false))
      );
  }

  public discoverByTopics(
    topics: ReadonlyArray<string>,
    options?: { language?: string; limit?: number }
  ): Observable<ContentSuggestion[]> {
    const cleanTopics = topics.map((t) => t.trim()).filter(Boolean);
    if (cleanTopics.length === 0) {
      return of([]);
    }
    const limit = Math.max(1, Math.min(MAX_LIMIT, options?.limit ?? DEFAULT_LIMIT));
    let params = new HttpParams()
      .set('topics', cleanTopics.join(','))
      .set('limit', String(limit));
    if (options?.language?.trim()) {
      params = params.set('lang', options.language.trim());
    }
    return this.http
      .get<ContentDiscoverResponseDTO>(`${this.baseUrl}/v1/discover`, { params })
      .pipe(
        map((resp) => mapContentDtosToSuggestions(resp?.suggestions, 'gutenberg')),
        catchError(() => of([]))
      );
  }
}