import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { MarkdownComponent } from './markdown.component';
import { injectCitationSuperscripts } from './citation-formatter';
import { describe, beforeEach, it, expect } from 'vitest';

describe('MarkdownComponent', () => {
  let component: MarkdownComponent;
  let fixture: ComponentFixture<MarkdownComponent>;
  let componentRef: ComponentRef<MarkdownComponent>;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [MarkdownComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(MarkdownComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;
  });

  it('should parse simple markdown paragraphs with Tailwind typography classes', () => {
    componentRef.setInput('content', 'Hello **World**');
    fixture.detectChanges();

    const compiled = fixture.nativeElement as HTMLElement;
    const p = compiled.querySelector('p');
    expect(p).toBeTruthy();
    expect(p?.className).toContain('leading-relaxed');
    expect(p?.innerHTML).toContain('Hello <strong>World</strong>');
  });

  it('should render a code block with a copy button and syntax highlighting', () => {
    componentRef.setInput('content', '```go\nfunc main() {}\n```');
    fixture.detectChanges();

    const compiled = fixture.nativeElement as HTMLElement;
    expect(compiled.querySelector('.code-block-wrapper')).toBeTruthy();
    expect(compiled.querySelector('.copy-btn')).toBeTruthy();
    expect(compiled.querySelector('.hljs')).toBeTruthy();
    expect(compiled.textContent).toContain('func main() {}');
  });

  it('renders superscript [1] citation pills safely across UTF-8 multibyte text, bold tokens, and highlightedSourceIndex', () => {
    const text = 'Šuppiluliuma ruled **Hatti**.';
    const utf8ByteEndBeforeClosingStars = new TextEncoder().encode(
      'Šuppiluliuma ruled **Hatti'
    ).length;

    const formatted = injectCitationSuperscripts(text, [
      {
        startIndex: 0,
        endIndex: utf8ByteEndBeforeClosingStars,
        url: 'https://en.wikipedia.org/wiki/Suppiluliuma_I',
        title: 'Suppiluliuma I - Wikipedia',
      },
    ]);

    expect(formatted.markdown).toContain('**Hatti**<sup class="citation-sup');
    expect(formatted.sources).toEqual([
      {
        index: 1,
        url: 'https://en.wikipedia.org/wiki/Suppiluliuma_I',
        title: 'Suppiluliuma I',
      },
    ]);

    componentRef.setInput('content', text);
    componentRef.setInput('citations', [
      {
        startIndex: 0,
        endIndex: new TextEncoder().encode(text).length,
        url: 'https://en.wikipedia.org/wiki/Suppiluliuma_I',
        title: 'Suppiluliuma I',
      },
    ]);
    fixture.detectChanges();

    const compiled = fixture.nativeElement as HTMLElement;
    let pill = compiled.querySelector('a.citation-pill') as HTMLAnchorElement;
    expect(pill).toBeTruthy();
    expect(pill.textContent).toBe('[1]');
    expect(pill.getAttribute('href')).toBe('https://en.wikipedia.org/wiki/Suppiluliuma_I');
    expect(pill.getAttribute('target')).toBe('_blank');
    expect(pill.classList.contains('citation-pill-highlighted')).toBe(false);
    expect(compiled.querySelector('strong')?.textContent).toBe('Hatti');

    componentRef.setInput('highlightedSourceIndex', 1);
    fixture.detectChanges();

    pill = compiled.querySelector('a.citation-pill') as HTMLAnchorElement;
    expect(pill.classList.contains('citation-pill-highlighted')).toBe(true);
  });
});