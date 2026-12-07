import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { DigestMeta } from '@org/llm-core-facade';
import { ChatDigestChapterComponent } from './chat-digest-chapter.component';

describe('ChatDigestChapterComponent', () => {
  let component: ChatDigestChapterComponent;
  let fixture: ComponentFixture<ChatDigestChapterComponent>;
  let componentRef: ComponentRef<ChatDigestChapterComponent>;

  const sampleDigest: DigestMeta = {
    id: 'digest-hittites-1',
    summary: 'Explored tablet sources outside Hattusa including Tapikka and Sapinuwa.',
    isSticky: false,
    tags: ['hittites', 'archives', 'cuneiform'],
    summarizedEvents: ['ev-1', 'ev-2', 'ev-3', 'ev-4'],
  };

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [ChatDigestChapterComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(ChatDigestChapterComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;

    componentRef.setInput('digest', sampleDigest);
    componentRef.setInput('chapterNumber', 1);
    fixture.detectChanges();
  });

  it('renders chapter number, summary, message count, and tag pills', () => {
    const text = (fixture.nativeElement as HTMLElement).textContent || '';
    expect(text).toContain('Chapter 1');
    expect(text).toContain('Show 4 messages');
    expect(text).toContain('Explored tablet sources outside Hattusa');
    expect(text).toContain('#hittites');
    expect(text).toContain('#archives');
  });

  it('emits toggled when header is clicked and tagClicked without toggling when a tag pill is clicked', () => {
    const toggleSpy = vi.spyOn(component.toggled, 'emit');
    const tagSpy = vi.spyOn(component.tagClicked, 'emit');

    const buttons = Array.from(
      fixture.nativeElement.querySelectorAll('button')
    ) as HTMLButtonElement[];

    const tagBtn = buttons.find((b) => b.textContent?.includes('#archives'));
    tagBtn?.click();
    expect(tagSpy).toHaveBeenCalledWith('archives');
    expect(toggleSpy).not.toHaveBeenCalled();

    buttons[0].click();
    expect(toggleSpy).toHaveBeenCalledWith('digest-hittites-1');
  });

  it('shows loading indicator when expanded and loading is true', () => {
    componentRef.setInput('expanded', true);
    componentRef.setInput('loading', true);
    fixture.detectChanges();

    expect((fixture.nativeElement as HTMLElement).textContent).toContain(
      'Loading archived turns for this chapter...'
    );
  });
});