import { TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import {
  HttpTestingController,
  provideHttpClientTesting,
} from '@angular/common/http/testing';
import { firstValueFrom } from 'rxjs';
import { describe, beforeEach, afterEach, it, expect } from 'vitest';
import {
  BADGER_API_BASE_URL,
  BadgerClientService,
} from './badger-client.service';

describe('BadgerClientService', () => {
  let service: BadgerClientService;
  let httpMock: HttpTestingController;

  beforeEach(() => {
    TestBed.configureTestingModule({
      providers: [
        BadgerClientService,
        provideHttpClient(),
        provideHttpClientTesting(),
      ],
    });
    service = TestBed.inject(BadgerClientService);
    httpMock = TestBed.inject(HttpTestingController);
  });

  afterEach(() => {
    httpMock.verify();
  });

  it('calls /v1/stores, /v1/tree, /v1/entries, /v1/entry, and /v1/graph with expected query params', async () => {
    const storesPromise = firstValueFrom(service.listStores());
    httpMock
      .expectOne('/api/badger/v1/stores')
      .flush({ stores: [{ name: 'thinkgraph', delimiter: ':', namespaces: [] }] });
    const stores = await storesPromise;
    expect(stores).toHaveLength(1);
    expect(stores[0].name).toBe('thinkgraph');

    const treePromise = firstValueFrom(
      service.getTree('thinkgraph', 'node:event:', ':'),
    );
    const treeReq = httpMock.expectOne(
      (r) =>
        r.url === '/api/badger/v1/tree' &&
        r.params.get('store') === 'thinkgraph' &&
        r.params.get('prefix') === 'node:event:' &&
        r.params.get('delimiter') === ':',
    );
    treeReq.flush({
      store: 'thinkgraph',
      prefix: 'node:event:',
      delimiter: ':',
      totalKeys: 3,
      buckets: [],
    });
    expect((await treePromise).totalKeys).toBe(3);

    const entriesPromise = firstValueFrom(
      service.listEntries({
        store: 'thinkgraph',
        prefix: 'node:event:',
        cursor: 'node:event:c1',
        limit: 25,
        reverse: true,
        includeValues: false,
      }),
    );
    const entriesReq = httpMock.expectOne(
      (r) =>
        r.url === '/api/badger/v1/entries' &&
        r.params.get('cursor') === 'node:event:c1' &&
        r.params.get('limit') === '25' &&
        r.params.get('reverse') === 'true' &&
        r.params.get('values') === 'false',
    );
    entriesReq.flush({
      store: 'thinkgraph',
      prefix: 'node:event:',
      entries: [],
      hasMore: false,
    });
    expect((await entriesPromise).hasMore).toBe(false);

    const blankEntry = await firstValueFrom(service.getEntry('thinkgraph', '  '));
    expect(blankEntry).toBeNull();

    const entryPromise = firstValueFrom(
      service.getEntry('thinkgraph', 'node:event:epic:c1:e1'),
    );
    httpMock
      .expectOne(
        (r) =>
          r.url === '/api/badger/v1/entry' &&
          r.params.get('key') === 'node:event:epic:c1:e1',
      )
      .flush({
        key: 'node:event:epic:c1:e1',
        sizeBytes: 42,
        version: 1,
        encoding: 'json',
      });
    expect((await entryPromise)?.sizeBytes).toBe(42);

    const graphPromise = firstValueFrom(
      service.getGraph({
        store: 'thinkgraph',
        seed: 'node:event:epic:c1:e1',
        hops: 2,
        limit: 80,
        includeIndexes: true,
      }),
    );
    httpMock
      .expectOne(
        (r) =>
          r.url === '/api/badger/v1/graph' &&
          r.params.get('seed') === 'node:event:epic:c1:e1' &&
          r.params.get('hops') === '2' &&
          r.params.get('include_indexes') === 'true',
      )
      .flush({ store: 'thinkgraph', nodes: [], edges: [] });
    expect((await graphPromise).nodes).toEqual([]);
  });

  it('respects custom BADGER_API_BASE_URL override', async () => {
    TestBed.resetTestingModule();
    TestBed.configureTestingModule({
      providers: [
        BadgerClientService,
        provideHttpClient(),
        provideHttpClientTesting(),
        { provide: BADGER_API_BASE_URL, useValue: 'http://127.0.0.1:8094/' },
      ],
    });
    const customSvc = TestBed.inject(BadgerClientService);
    const customMock = TestBed.inject(HttpTestingController);

    const p = firstValueFrom(customSvc.listStores());
    customMock.expectOne('http://127.0.0.1:8094/v1/stores').flush({ stores: [] });
    expect(await p).toEqual([]);
    customMock.verify();
  });
});