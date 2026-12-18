import { Injectable, InjectionToken, inject } from '@angular/core';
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
  FileIndexSearchResponseDTO,
  FileIndexSuggestionDTO,
  FileIndexSyncStatsDTO,
  FileSearchOptions,
  FileSuggestion,
} from './file-client.models';

export const DEFAULT_FILE_INDEX_BASE_URL = '/api/fileindex';
const DEFAULT_LIMIT = 8;
const MAX_LIMIT = 25;

export const FILE_INDEX_BASE_URL = new InjectionToken<string>('FILE_INDEX_BASE_URL', {
  providedIn: 'root',
  factory: () => DEFAULT_FILE_INDEX_BASE_URL,
});

function normalizeBaseUrl(rawBaseUrl: string): string {
  const trimmed = (rawBaseUrl || '').trim().replace(/\/+$/, '');
  return trimmed || DEFAULT_FILE_INDEX_BASE_URL;
}

function normalizeRelPath(rawPath: string): string {
  return (rawPath || '').trim().replace(/\\/g, '/').replace(/^\/+/, '');
}

export function buildCanonicalFsUri(relPath: string): string {
  const clean = normalizeRelPath(relPath);
  return clean ? `fs://${clean}` : '';
}

export function mapFileIndexDtosToSuggestions(
  dtos: FileIndexSuggestionDTO[] | undefined,
  fallbackScope = ''
): FileSuggestion[] {
  if (!dtos || dtos.length === 0) {
    return [];
  }

  const out: FileSuggestion[] = [];
  for (const dto of dtos) {
    const cleanPath = normalizeRelPath(dto?.path || '');
    if (!cleanPath) {
      continue;
    }
    const scope = (dto?.scope || fallbackScope || '').trim();
    const uri = (dto?.uri || '').trim() || buildCanonicalFsUri(cleanPath);
    if (!uri) {
      continue;
    }
    const title =
      (dto?.title || '').trim() ||
      cleanPath.split('/').pop() ||
      cleanPath;
    const id = (dto?.id || '').trim() || (scope ? `${scope}:${cleanPath}` : uri);

    const suggestion: FileSuggestion = {
      id,
      scope,
      path: cleanPath,
      uri,
      title,
      score: typeof dto?.score === 'number' ? dto.score : 0,
    };

    if (dto?.description?.trim()) {
      suggestion.description = dto.description.trim();
    }
    if (Array.isArray(dto?.tags) && dto.tags.length > 0) {
      suggestion.tags = dto.tags.filter(Boolean);
    }
    if (Array.isArray(dto?.headings) && dto.headings.length > 0) {
      suggestion.headings = dto.headings.filter(Boolean);
    }
    out.push(suggestion);
  }
  return out;
}

@Injectable({ providedIn: 'root' })
export class FileIndexClientService {
  private http = inject(HttpClient);
  private baseUrl = normalizeBaseUrl(inject(FILE_INDEX_BASE_URL));

  public searchFiles(
    rawQuery: string,
    options?: FileSearchOptions
  ): Observable<FileSuggestion[]> {
    const query = (rawQuery || '').trim();
    const scope = (options?.scope || '').trim();
    const allowEmpty = options?.allowEmptyQuery ?? false;

    if (!query && !allowEmpty) {
      return of([]);
    }

    const limit = Math.max(1, Math.min(MAX_LIMIT, options?.limit ?? DEFAULT_LIMIT));
    let params = new HttpParams()
      .set('q', query)
      .set('limit', String(limit));

    if (scope) {
      params = params.set('scope', scope);
    }

    const endpoint = `${this.baseUrl}/v1/search`;
    return this.http
      .get<FileIndexSearchResponseDTO>(endpoint, { params })
      .pipe(
        map((resp) => mapFileIndexDtosToSuggestions(resp?.suggestions, resp?.scope || scope)),
        catchError(() => of([]))
      );
  }

  public syncScope(scope: string): Observable<FileIndexSyncStatsDTO | null> {
    const cleanScope = (scope || '').trim();
    if (!cleanScope) {
      return of(null);
    }
    const params = new HttpParams().set('scope', cleanScope);
    const endpoint = `${this.baseUrl}/v1/sync`;
    return this.http
      .post<FileIndexSyncStatsDTO>(endpoint, null, { params })
      .pipe(catchError(() => of(null)));
  }

  public createAutocompleteStream(
    query$: Observable<string>,
    debounceMs = 150,
    options?: FileSearchOptions
  ): Observable<FileSuggestion[]> {
    const allowEmpty = options?.allowEmptyQuery ?? false;
    return query$.pipe(
      map((q) => (q || '').trim()),
      debounce((q) => (q ? timer(debounceMs) : of(0))),
      distinctUntilChanged(),
      switchMap((q) => (q || allowEmpty ? this.searchFiles(q, options) : of([])))
    );
  }
}