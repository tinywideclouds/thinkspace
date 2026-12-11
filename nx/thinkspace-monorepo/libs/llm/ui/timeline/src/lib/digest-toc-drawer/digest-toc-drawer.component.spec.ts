import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { TocDigestEntry } from '@org/llm-domain-chat';
import { DigestTocDrawerComponent } from './digest-toc-drawer.component';

describe('DigestTocDrawerComponent', () => {
  let component: DigestTocDrawerComponent;
  let fixture: ComponentFixture<DigestTocDrawerComponent>;
  let componentRef: ComponentRef<DigestTocDrawerComponent>;

  const sampleEntry: TocDigestEntry = {
    digest: {
      id: 'd-1',
      title: 'Hittite Archives',
      summary: 'Explored tablet archives in Tapikka and Sapinuwa.',
      isSticky: false,
      tags: ['hittites', 'archives'],
      summarizedEvents: ['ev-1', 'ev-2'],
    },
    heading: 'Hittite Archives',
    chapterNumber: 1,
    expanded: true,
    loading: false,
    pinnedUI: false,
    pinnedContext: false,
    matchesHud: true,
    hoverMatch: false,
    turnCount: 1,
  };

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [DigestTocDrawerComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(DigestTocDrawerComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;
    componentRef.setInput('isOpen', true);
    componentRef.setInput('primaryEntries', [sampleEntry]);
    await fixture.whenStable();
    fixture.detectChanges();
  });

  it('renders TOC headings, Follow HUD toggle, expanded summary, and emits jump, tag, and pin events', () => {
    const hudSpy = vi.spyOn(component.followHudToggled, 'emit');
    const headingSpy = vi.spyOn(component.headingClicked, 'emit');
    const jumpSpy = vi.spyOn(component.jumpToDigestRequested, 'emit');
    const pinSpy = vi.spyOn(component.pinChanged, 'emit');

    const text = (fixture.nativeElement as HTMLElement).textContent || '';
    expect(text).toContain('Table of Contents');
    expect(text).toContain('Hittite Archives');
    expect(text).toContain('Explored tablet archives');

    const buttons = Array.from(
      fixture.nativeElement.querySelectorAll('button')
    ) as HTMLButtonElement[];

    buttons.find((b) => b.textContent?.includes('HUD ON'))?.click();
    expect(hudSpy).toHaveBeenCalledTimes(1);

    buttons.find((b) => b.textContent?.includes('Hittite Archives'))?.click();
    expect(headingSpy).toHaveBeenCalledWith('d-1');

    buttons.find((b) => b.textContent?.includes('Show in timeline'))?.click();
    expect(jumpSpy).toHaveBeenCalledWith('d-1');

    buttons.find((b) => b.textContent?.trim() === '🧠')?.click();
    expect(pinSpy).toHaveBeenCalledWith({ digestId: 'd-1', pinContext: true });
  });
});