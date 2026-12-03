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
    const markdownEl = compiled.querySelector('llm-markdown') as HTMLElement;

    expect(markdownEl).toBeTruthy();
    expect(markdownEl.textContent).toContain('Hello Markdown');
    expect(markdownEl.parentElement?.getAttribute('style')).toContain('--llm-font-scale');
  });

  it('should render Thinking indicator when content is empty', () => {
    componentRef.setInput('content', '');
    fixture.detectChanges();

    const compiled = fixture.nativeElement as HTMLElement;
    expect(compiled.textContent).toContain('Thinking...');
    expect(compiled.querySelector('llm-markdown')).toBeNull();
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
});