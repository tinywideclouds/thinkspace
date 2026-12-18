import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { of } from 'rxjs';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { BadgerClientService } from '@org/badger-state';
import { BadgerExplorerComponent } from './badger-explorer.component';

describe('BadgerExplorerComponent', () => {
  let component: BadgerExplorerComponent;
  let fixture: ComponentFixture<BadgerExplorerComponent>;
  let componentRef: ComponentRef<BadgerExplorerComponent>;

  const mockClient = {
    listStores: vi.fn(() =>
      of([{ name: 'thinkgraph', delimiter: ':', namespaces: [] }]),
    ),
    getTree: vi.fn(() =>
      of({
        store: 'thinkgraph',
        prefix: '',
        delimiter: ':',
        totalKeys: 1,
        buckets: [
          {
            prefix: 'node:event:',
            segment: 'node:event',
            label: 'Graph Events',
            keyCount: 1,
            hasChildren: true,
          },
        ],
      }),
    ),
    listEntries: vi.fn(() =>
      of({
        store: 'thinkgraph',
        prefix: '',
        entries: [
          {
            key: 'node:event:epic-nodes:c1:e1',
            sizeBytes: 96,
            version: 1,
            encoding: 'deferred',
          },
        ],
        hasMore: false,
      }),
    ),
    getEntry: vi.fn((_s: string, key: string) =>
      of({
        key,
        namespace: 'node:event',
        sizeBytes: 96,
        version: 1,
        encoding: 'json',
        valuePreview: '{"content":"Hello"}',
      }),
    ),
    getGraph: vi.fn(() =>
      of({
        store: 'thinkgraph',
        nodes: [
          {
            id: 'node:event:epic-nodes:c1:e1',
            key: 'node:event:epic-nodes:c1:e1',
            kind: 'prompt',
            title: 'Hello prompt',
            sizeBytes: 96,
          },
        ],
        edges: [],
      }),
    ),
  };

  beforeEach(async () => {
    vi.clearAllMocks();
    await TestBed.configureTestingModule({
      imports: [BadgerExplorerComponent],
      providers: [{ provide: BadgerClientService, useValue: mockClient }],
    }).compileComponents();

    fixture = TestBed.createComponent(BadgerExplorerComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;
    componentRef.setInput('initialScopeFilter', 'epic-nodes');
    fixture.detectChanges();
  });

  it('boots store with initialScopeFilter, renders graph + key browser, opens inspector on key click, and emits closed', () => {
    const closeSpy = vi.spyOn(component.closed, 'emit');
    const host = fixture.nativeElement as HTMLElement;

    expect(host.textContent).toContain('Badger Explorer');
    expect(host.textContent).toContain('1 nodes · 0 edges');
    expect(host.textContent).toContain('Hello prompt');

    component.store.inspectKey('node:event:epic-nodes:c1:e1');
    fixture.detectChanges();
    expect(host.querySelector('badger-record-inspector')).toBeTruthy();
    expect(host.textContent).toContain('{"content":"Hello"}');

    const closeBtn = host.querySelector(
      'button[aria-label="Close Badger Explorer"]',
    ) as HTMLButtonElement;
    closeBtn.click();
    expect(closeSpy).toHaveBeenCalledTimes(1);
  });
});