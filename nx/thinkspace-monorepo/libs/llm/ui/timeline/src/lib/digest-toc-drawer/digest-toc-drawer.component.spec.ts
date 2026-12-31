import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { TocDigestEntry } from '@org/llm-domain-chat';
import { DigestTocDrawerComponent } from './digest-toc-drawer.component';

describe('DigestTocDrawerComponent', () => {
  let component: DigestTocDrawerComponent;
  let fixture: ComponentFixture<DigestTocDrawerComponent>;
  let componentRef: ComponentRef<DigestTocDrawerComponent>;

  const makeEntry = (
    id: string,
    heading: string,
    summary: string,
    chapterNumber: number | null = null
  ): TocDigestEntry => ({
    digest: {
      id,
      kind: 'main',
      title: heading,
      summary,
      isSticky: false,
      tags: ['hittites', 'archives'],
      summarizedEvents: ['ev-1', 'ev-2'],
    },
    heading,
    chapterNumber,
    expanded: true,
    loading: false,
    pinnedUI: false,
    pinnedContext: false,
    matchesHud: true,
    hoverMatch: false,
    turnCount: 1,
  });

  const olderEntry = makeEntry(
    'd-1',
    'Hittite Archives',
    'Explored tablet archives in Tapikka and Sapinuwa.',
    1
  );
  const latestEntry = makeEntry(
    'd-2',
    'Treaty of Kadesh',
    'Examined silver tablet parity clauses.',
    2
  );

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [DigestTocDrawerComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(DigestTocDrawerComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;
    componentRef.setInput('isOpen', true);
    componentRef.setInput('primaryEntries', [olderEntry, latestEntry]);
    await fixture.whenStable();
    fixture.detectChanges();
  });

  it('anchors the scroll viewport to bottom with older digests first, latest digest at the bottom, and "Load older" at the top', () => {
    const loadOlderSpy = vi.spyOn(component.loadPreviousDigests, 'emit');

    expect(component.viewport()?.initialScrollPosition()).toBe('bottom');

    componentRef.setInput('hasMoreDigests', true);
    fixture.detectChanges();

    const host = fixture.nativeElement as HTMLElement;
    const loadOlderBtn = host.querySelector(
      'button[aria-label="Load older digests"]'
    ) as HTMLButtonElement;
    expect(loadOlderBtn).toBeTruthy();
    expect(loadOlderBtn.textContent).toContain('↑ Load older');

    const headings = Array.from(
      host.querySelectorAll('button[aria-expanded] .font-bold.text-gray-800')
    ).map((el) => el.textContent?.trim());
    expect(headings).toEqual(['Hittite Archives', 'Treaty of Kadesh']);

    loadOlderBtn.click();
    expect(loadOlderSpy).toHaveBeenCalledTimes(1);
    expect(component.viewport()?.scrollState()).toBe('manual');
  });

  it('renders TOC headings, Follow HUD toggle, expanded summary, inline chapter tag editor, and emits jump, tag, pin, and tagsUpdated events', () => {
    const hudSpy = vi.spyOn(component.followHudToggled, 'emit');
    const headingSpy = vi.spyOn(component.headingClicked, 'emit');
    const jumpSpy = vi.spyOn(component.jumpToDigestRequested, 'emit');
    const pinSpy = vi.spyOn(component.pinChanged, 'emit');
    const tagsUpdatedSpy = vi.spyOn(component.tagsUpdated, 'emit');

    const host = fixture.nativeElement as HTMLElement;
    const text = host.textContent || '';
    expect(text).toContain('Table of Contents');
    expect(text).toContain('Hittite Archives');
    expect(text).toContain('Treaty of Kadesh');

    const buttons = Array.from(host.querySelectorAll('button')) as HTMLButtonElement[];

    buttons.find((b) => b.textContent?.includes('HUD ON'))?.click();
    expect(hudSpy).toHaveBeenCalledTimes(1);

    buttons.find((b) => b.textContent?.includes('Hittite Archives'))?.click();
    expect(headingSpy).toHaveBeenCalledWith('d-1');

    buttons.find((b) => b.textContent?.includes('Show in timeline'))?.click();
    expect(jumpSpy).toHaveBeenCalledWith('d-1');

    buttons.find((b) => b.textContent?.trim() === '🧠')?.click();
    expect(pinSpy).toHaveBeenCalledWith({ digestId: 'd-1', pinContext: true });

    const editTagsBtn = host.querySelector(
      'button[aria-label="Edit tags for Hittite Archives"]'
    ) as HTMLButtonElement;
    editTagsBtn.click();
    fixture.detectChanges();

    const editInput = host.querySelector(
      'input[aria-label="Edit chapter tags"]'
    ) as HTMLInputElement;
    expect(editInput.value).toBe('hittites, archives');
    editInput.value = '[Film], #Sinners';
    editInput.dispatchEvent(new Event('input'));
    fixture.detectChanges();

    const saveBtn = Array.from(host.querySelectorAll('button')).find(
      (b) => b.textContent?.trim() === 'Save'
    ) as HTMLButtonElement;
    saveBtn.click();

    expect(tagsUpdatedSpy).toHaveBeenCalledWith({
      digestId: 'd-1',
      tags: ['film', 'sinners'],
    });
  });
});