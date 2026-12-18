import { Injectable, InjectionToken, inject } from '@angular/core';
import { HttpClient, HttpParams } from '@angular/common/http';
import { Observable, of } from 'rxjs';
import { map } from 'rxjs/operators';
import {
  BadgerEntriesPage,
  BadgerEntryRecord,
  BadgerGraphQuery,
  BadgerGraphSnapshot,
  BadgerStoreSummary,
  BadgerStoresResponse,
  BadgerTreeResult,
} from './badger.models';

export const DEFAULT_BADGER_API_BASE_URL = '/api/badger';

export const BADGER_API_BASE_URL = new InjectionToken<string>(
  'BADGER_API_BASE_URL',
  {
    providedIn: 'root',
    factory: () => DEFAULT_BADGER_API_BASE_URL,
  },
);

function normalizeBaseUrl(raw: string): string {
  const trimmed = (raw || '').trim().replace(/\/+$/, '');
  return trimmed || DEFAULT_BADGER_API_BASE_URL;
}

@Injectable({ providedIn: 'root' })
export class BadgerClientService {
  private http = inject(HttpClient);
  private baseUrl = normalizeBaseUrl(inject(BADGER_API_BASE_URL));

  public listStores(): Observable<BadgerStoreSummary[]> {
    return this.http
      .get<BadgerStoresResponse>(`${this.baseUrl}/v1/stores`)
      .pipe(map((resp) => resp?.stores ?? []));
  }

  public getTree(
    store: string,
    prefix = '',
    delimiter = ':',
  ): Observable<BadgerTreeResult> {
    let params = new HttpParams().set('store', store).set('prefix', prefix);
    if (delimiter) {
      params = params.set('delimiter', delimiter);
    }
    return this.http.get<BadgerTreeResult>(`${this.baseUrl}/v1/tree`, {
      params,
    });
  }

  public listEntries(options: {
    store: string;
    prefix?: string;
    filter?: string;
    cursor?: string;
    limit?: number;
    reverse?: boolean;
    includeValues?: boolean;
  }): Observable<BadgerEntriesPage> {
    let params = new HttpParams()
      .set('store', options.store)
      .set('prefix', options.prefix ?? '')
      .set('values', String(options.includeValues ?? false));

    if (options.filter?.trim()) {
      params = params.set('filter', options.filter.trim());
    }
    if (options.cursor) {
      params = params.set('cursor', options.cursor);
    }
    if (options.limit && options.limit > 0) {
      params = params.set('limit', String(options.limit));
    }
    if (options.reverse) {
      params = params.set('reverse', 'true');
    }

    return this.http.get<BadgerEntriesPage>(`${this.baseUrl}/v1/entries`, {
      params,
    });
  }

  public getEntry(
    store: string,
    key: string,
  ): Observable<BadgerEntryRecord | null> {
    const cleanKey = (key || '').trim();
    if (!cleanKey) {
      return of(null);
    }
    const params = new HttpParams().set('store', store).set('key', cleanKey);
    return this.http.get<BadgerEntryRecord>(`${this.baseUrl}/v1/entry`, {
      params,
    });
  }

  public getGraph(query: BadgerGraphQuery): Observable<BadgerGraphSnapshot> {
    let params = new HttpParams().set('store', query.store);
    if (query.prefix) {
      params = params.set('prefix', query.prefix);
    }
    if (query.filter?.trim()) {
      params = params.set('filter', query.filter.trim());
    }
    if (query.seed) {
      params = params.set('seed', query.seed);
    }
    if (query.hops && query.hops > 0) {
      params = params.set('hops', String(query.hops));
    }
    if (query.limit && query.limit > 0) {
      params = params.set('limit', String(query.limit));
    }
    if (query.includeIndexes !== undefined) {
      params = params.set('include_indexes', String(query.includeIndexes));
    }
    return this.http.get<BadgerGraphSnapshot>(`${this.baseUrl}/v1/graph`, {
      params,
    });
  }
}