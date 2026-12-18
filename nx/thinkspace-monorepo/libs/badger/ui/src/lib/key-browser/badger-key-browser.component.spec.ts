import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { BadgerKeyBrowserComponent } from './badger-key-browser.component';

describe('BadgerKeyBrowserComponent', () => {
  let component: BadgerKeyBrowserComponent;
  let fixture: ComponentFixture<BadgerKeyBrowserComponent>;
  let componentRef: ComponentRef<BadgerKeyBrowserComponent>;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [BadgerKeyBrowserComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(BadgerKeyBrowserComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;
    componentRef.setInput('activeStore', 'thinkgraph');
    componentRef.setInput('activePrefix', 'node:event:');
    componentRef.setInput('breadcrumbs', [
      { label: 'node', prefix: 'node:' },
      { label: 'event', prefix: 'node:event:' },
    ]);
    componentRef.setInput('buckets', [
      {
        prefix: 'node:event:epic-nodes:',
        segment: 'epic-nodes',
        label: 'Epic Space',
        keyCount: 4,
        hasChildren: true,
      },
    ]);
    componentRef.setInput('entries', [
      {
        key: 'node:event:epic-nodes:chat-1:ev-1',
        sizeBytes: 512,
        version: 1,
        encoding: 'json',
      },
    ]);
    fixture.detectChanges();
  });

  it('renders breadcrumbs, prefix buckets, relative key rows, and emits navigation and seed events', () => {
    const prefixSpy = vi.spyOn(component.prefixSelected, 'emit');
    const keySpy = vi.spyOn(component.keySelected, 'emit');
    const seedSpy = vi.spyOn(component.keySeedRequested, 'emit');
    const filterSpy = vi.spyOn(component.scopeFilterChanged, 'emit');

    const host = fixture.nativeElement as HTMLElement;
    expect(host.textContent).toContain('thinkgraph');
    expect(host.textContent).toContain('epic-nodes:');
    expect(host.textContent).toContain('epic-nodes:chat-1:ev-1');
    expect(host.textContent).toContain('512 B');

    const buttons = Array.from(host.querySelectorAll('button')) as HTMLButtonElement[];
    buttons.find((b) => b.textContent?.includes('epic-nodes:'))?.click();
    expect(prefixSpy).toHaveBeenCalledWith('node:event:epic-nodes:');

    buttons.find((b) => b.textContent?.includes('epic-nodes:chat-1:ev-1'))?.click();
    expect(keySpy).toHaveBeenCalledWith('node:event:epic-nodes:chat-1:ev-1');

    const seedBtn = host.querySelector(
      'button[aria-label="Seed graph from key"]',
    ) as HTMLButtonElement;
    seedBtn.click();
    expect(seedSpy).toHaveBeenCalledWith('node:event:epic-nodes:chat-1:ev-1');

    const filterInput = host.querySelector(
      'input[aria-label="Filter keys or nodes"]',
    ) as HTMLInputElement;
    filterInput.value = 'epic';
    filterInput.dispatchEvent(new Event('input'));
    expect(filterSpy).toHaveBeenCalledWith('epic');
  });
});