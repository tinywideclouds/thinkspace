import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { ModelMessageBlockComponent } from './model-message-block.component';
import { TimelineFacade } from '../../timeline.facade';
import { describe, beforeEach, it, expect, vi } from 'vitest';

describe('ModelMessageBlockComponent', () => {
  let component: ModelMessageBlockComponent;
  let fixture: ComponentFixture<ModelMessageBlockComponent>;
  let componentRef: ComponentRef<ModelMessageBlockComponent>;
  let mockFacade: {
    getCachedContextRecipe: ReturnType<typeof vi.fn>;
    inspectContextRecipe: ReturnType<typeof vi.fn>;
    openRecipeModal: ReturnType<typeof vi.fn>;
  };

  beforeEach(async () => {
    mockFacade = {
      getCachedContextRecipe: vi.fn(() => null),
      inspectContextRecipe: vi.fn().mockResolvedValue(null),
      openRecipeModal: vi.fn(),
    };

    await TestBed.configureTestingModule({
      imports: [ModelMessageBlockComponent],
      providers: [{ provide: TimelineFacade, useValue: mockFacade }],
    }).compileComponents();

    fixture = TestBed.createComponent(ModelMessageBlockComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;

    componentRef.setInput('source', 'model');
    componentRef.setInput('content', 'Hello **Markdown**');

    await fixture.whenStable();
    fixture.detectChanges();
  });

  it('should render markdown content inside a font-scalable container', () => {
    const compiled = fixture.nativeElement as HTMLElement;
    const markdownEl = compiled.querySelector('ui-markdown') as HTMLElement;

    expect(markdownEl).toBeTruthy();
    expect(markdownEl.textContent).toContain('Hello Markdown');
    expect(markdownEl.parentElement?.getAttribute('style')).toContain('--llm-font-scale');
  });

  it('should render Thinking indicator when content is empty', () => {
    componentRef.setInput('content', '');
    fixture.detectChanges();

    const compiled = fixture.nativeElement as HTMLElement;
    expect(compiled.textContent).toContain('Thinking...');
    expect(compiled.querySelector('ui-markdown')).toBeNull();
  });

  it('should emit tagHover and tagClick events when tags are interacted with', () => {
    const hoverSpy = vi.spyOn(component.tagHover, 'emit');
    const clickSpy = vi.spyOn(component.tagClick, 'emit');

    componentRef.setInput('tags', ['architecture']);
    fixture.detectChanges();

    const tagPill = fixture.nativeElement.querySelector('span[role="button"]') as HTMLElement;
    expect(tagPill.textContent).toContain('#architecture');

    tagPill.dispatchEvent(new MouseEvent('mouseenter'));
    expect(hoverSpy).toHaveBeenCalledWith('architecture');

    tagPill.click();
    expect(clickSpy).toHaveBeenCalledWith('architecture');
  });

  it('renders Incomplete badge and alert footer when stream_interrupted metadata is present', () => {
    componentRef.setInput('content', 'Hurrian Hymn No. 6 was played on a 9-stringed sammûm lyre.');
    componentRef.setInput('metadata', {
      stream_interrupted: 'true',
      stream_error: 'generation stream stalled with no chunks for 3m0s: context deadline exceeded',
    });
    fixture.detectChanges();

    const compiled = fixture.nativeElement as HTMLElement;
    expect(compiled.textContent).toContain('Incomplete');

    const alertBox = compiled.querySelector('[aria-label="Incomplete model response"]') as HTMLElement;
    expect(alertBox).toBeTruthy();
    expect(alertBox.textContent).toContain('Partial response saved');
    expect(alertBox.textContent).toContain('context deadline exceeded');
  });

  it('renders inline [1] citation superscripts, Sources footer with retrieval checkmark, and reactive hover highlighting', () => {
    const text = 'Gilgamesh ruled Uruk in ancient Mesopotamia.';
    const wikiUrl = 'https://en.wikipedia.org/wiki/Epic_of_Gilgamesh';

    componentRef.setInput('content', text);
    componentRef.setInput('metadata', {
      url_sources: JSON.stringify([
        {
          url: wikiUrl,
          title: 'Epic of Gilgamesh - Wikipedia',
          status: 'URL_RETRIEVAL_STATUS_SUCCESS',
        },
      ]),
      citations: JSON.stringify([
        {
          startIndex: 0,
          endIndex: new TextEncoder().encode(text).length,
          url: wikiUrl,
          title: 'Epic of Gilgamesh',
        },
      ]),
    });
    fixture.detectChanges();

    const compiled = fixture.nativeElement as HTMLElement;
    let inlinePill = compiled.querySelector('a.citation-pill') as HTMLAnchorElement;
    expect(inlinePill).toBeTruthy();
    expect(inlinePill.textContent).toBe('[1]');

    const footer = compiled.querySelector('[aria-label="Grounded sources"]') as HTMLElement;
    expect(footer).toBeTruthy();
    expect(footer.textContent).toContain('Sources');
    expect(footer.textContent).toContain('[1]');
    expect(footer.textContent).toContain('Epic of Gilgamesh');
    expect(footer.textContent).toContain('✓');

    const footerLink = footer.querySelector('a') as HTMLAnchorElement;
    footerLink.dispatchEvent(new MouseEvent('mouseenter'));
    fixture.detectChanges();

    inlinePill = compiled.querySelector('a.citation-pill') as HTMLAnchorElement;
    expect(inlinePill.classList.contains('citation-pill-highlighted')).toBe(true);

    footerLink.dispatchEvent(new MouseEvent('mouseleave'));
    fixture.detectChanges();

    inlinePill = compiled.querySelector('a.citation-pill') as HTMLAnchorElement;
    expect(inlinePill.classList.contains('citation-pill-highlighted')).toBe(false);
  });

  it('renders VIRTUAL_WORKBENCH_OK with a green checkmark and FETCH_FAILED with an amber warning badge', () => {
    const okUrl = 'https://en.wikipedia.org/wiki/Hurrian_songs';
    const failedUrl = 'https://en.wikipedia.org/wiki/Missing_Page';

    componentRef.setInput('content', 'Hurrian Hymn No. 6 was discovered at Ugarit.');
    componentRef.setInput('metadata', {
      url_sources: JSON.stringify([
        {
          url: okUrl,
          title: 'Hurrian songs',
          status: 'VIRTUAL_WORKBENCH_OK',
        },
        {
          url: failedUrl,
          title: 'Missing Page',
          status: 'FETCH_FAILED',
        },
      ]),
    });
    fixture.detectChanges();

    const footer = (fixture.nativeElement as HTMLElement).querySelector(
      '[aria-label="Grounded sources"]'
    ) as HTMLElement;
    expect(footer).toBeTruthy();

    const links = Array.from(footer.querySelectorAll('a')) as HTMLAnchorElement[];
    expect(links).toHaveLength(2);

    expect(links[0].getAttribute('href')).toBe(okUrl);
    expect(links[0].textContent).toContain('Hurrian songs');
    expect(links[0].textContent).toContain('✓');
    expect(links[0].className).toContain('bg-white');

    expect(links[1].getAttribute('href')).toBe(failedUrl);
    expect(links[1].textContent).toContain('Missing Page');
    expect(links[1].textContent).toContain('⚠');
    expect(links[1].className).toContain('bg-amber-50');
  });
});