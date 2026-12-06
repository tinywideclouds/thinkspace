import {
  Component,
  input,
  computed,
  HostListener,
  ViewEncapsulation,
  inject,
} from '@angular/core';
import { DomSanitizer } from '@angular/platform-browser';
import { CitationSpan, UrlSourceStatus } from '@org/llm-core-facade';
import { Marked, Tokens } from 'marked';
import DOMPurify from 'dompurify';
import hljs from 'highlight.js/lib/core';
import go from 'highlight.js/lib/languages/go';
import typescript from 'highlight.js/lib/languages/typescript';
import json from 'highlight.js/lib/languages/json';
import bash from 'highlight.js/lib/languages/bash';
import xml from 'highlight.js/lib/languages/xml';
import plaintext from 'highlight.js/lib/languages/plaintext';
import { injectCitationSuperscripts } from './citation-formatter';

hljs.registerLanguage('go', go);
hljs.registerLanguage('typescript', typescript);
hljs.registerLanguage('json', json);
hljs.registerLanguage('bash', bash);
hljs.registerLanguage('xml', xml);
hljs.registerLanguage('html', xml);
hljs.registerLanguage('plaintext', plaintext);

function escapeHtml(raw: string): string {
  return raw
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;');
}

const tailwindMarked = new Marked({
  renderer: {
    heading({ tokens, depth }: Tokens.Heading): string {
      const body = this.parser.parseInline(tokens);
      switch (depth) {
        case 1:
          return `<h1 class="mt-4 mb-2 text-[1.4em] font-bold leading-snug text-gray-900">${body}</h1>`;
        case 2:
          return `<h2 class="mt-4 mb-2 text-[1.25em] font-bold leading-snug text-gray-900">${body}</h2>`;
        case 3:
          return `<h3 class="mt-4 mb-2 text-[1.125em] font-semibold leading-snug text-gray-900">${body}</h3>`;
        default:
          return `<h${depth} class="mt-3 mb-2 text-[1em] font-semibold leading-snug text-gray-700">${body}</h${depth}>`;
      }
    },
    paragraph({ tokens }: Tokens.Paragraph): string {
      const body = this.parser.parseInline(tokens);
      return `<p class="mt-0 mb-3 last:mb-0 text-[1em] text-gray-900 leading-relaxed">${body}</p>`;
    },
    list(token: Tokens.List): string {
      const tag = token.ordered ? 'ol' : 'ul';
      const listStyle = token.ordered ? 'list-decimal' : 'list-disc';
      const itemsHtml = token.items.map((item) => this.listitem(item)).join('');
      return `<${tag} class="mt-0 mb-3 pl-6 ${listStyle} text-[1em] text-gray-900 leading-relaxed space-y-1">${itemsHtml}</${tag}>`;
    },
    blockquote({ tokens }: Tokens.Blockquote): string {
      const body = this.parser.parse(tokens);
      return `<blockquote class="mt-0 mb-4 py-2 px-4 border-l-4 border-gray-300 bg-gray-100 text-gray-700 rounded-r text-[1em]">${body}</blockquote>`;
    },
    hr(): string {
      return '<hr class="my-4 border-0 border-t border-gray-200" />';
    },
    codespan({ text }: Tokens.Codespan): string {
      return `<code class="px-1.5 py-0.5 rounded bg-gray-200/80 text-pink-700 font-mono text-[0.92em]">${escapeHtml(text)}</code>`;
    },
    link({ href, title, tokens }: Tokens.Link): string {
      const body = this.parser.parseInline(tokens);
      const safeHref = escapeHtml(href || '');
      const titleAttr = title ? ` title="${escapeHtml(title)}"` : '';
      return `<a href="${safeHref}" target="_blank" rel="noopener noreferrer"${titleAttr} class="text-sky-700 hover:text-sky-900 underline decoration-sky-300 underline-offset-2 transition-colors">${body}</a>`;
    },
    code({ text, lang }: Tokens.Code): string {
      const language = (lang || 'plaintext').trim() || 'plaintext';
      const validLanguage = hljs.getLanguage(language) ? language : 'plaintext';
      const highlighted = hljs.highlight(text, {
        language: validLanguage,
      }).value;

      return `
        <div class="code-block-wrapper my-4 rounded-lg overflow-hidden border border-gray-700 shadow-xs">
          <div class="code-header bg-gray-800 px-3 py-1.5 flex justify-between items-center border-b border-gray-700">
            <span class="code-lang text-gray-400 text-[11px] font-mono uppercase tracking-wider">${escapeHtml(language)}</span>
            <button type="button" class="copy-btn bg-gray-700 hover:bg-gray-600 text-gray-100 rounded px-2 py-1 text-[11px] font-medium cursor-pointer transition-colors border-0">Copy</button>
          </div>
          <pre class="m-0 p-3 bg-gray-900 overflow-x-auto text-gray-100 font-mono text-[0.92em] leading-relaxed"><code class="hljs ${validLanguage}">${highlighted}</code></pre>
        </div>
      `;
    },
  },
});

@Component({
  selector: 'llm-markdown',
  standalone: true,
  encapsulation: ViewEncapsulation.None,
  templateUrl: './markdown.component.html',
  styleUrl: './markdown.component.scss',
})
export class MarkdownComponent {
  public content = input.required<string>();
  public citations = input<CitationSpan[]>([]);
  public urlSources = input<UrlSourceStatus[]>([]);
  public highlightedSourceIndex = input<number | null>(null);

  private sanitizer = inject(DomSanitizer);

  public safeHtml = computed(() => {
    const rawContent = this.content();
    if (!rawContent) return '';

    const { markdown } = injectCitationSuperscripts(
      rawContent,
      this.citations(),
      this.urlSources(),
      this.highlightedSourceIndex()
    );

    const html = tailwindMarked.parse(markdown) as string;

    const sanitized = DOMPurify.sanitize(html, {
      ALLOWED_TAGS: [
        'div',
        'span',
        'button',
        'pre',
        'code',
        'h1',
        'h2',
        'h3',
        'h4',
        'h5',
        'h6',
        'p',
        'ul',
        'ol',
        'li',
        'strong',
        'em',
        'sup',
        'hr',
        'br',
        'a',
        'blockquote',
      ],
      ALLOWED_ATTR: ['class', 'href', 'target', 'rel', 'title', 'type', 'data-source-index'],
      ADD_ATTR: ['target'],
    });

    return this.sanitizer.bypassSecurityTrustHtml(sanitized);
  });

  @HostListener('click', ['$event'])
  onClick(event: Event): void {
    const target = event.target as HTMLElement | null;
    if (target && target.classList.contains('copy-btn')) {
      const wrapper = target.closest('.code-block-wrapper');
      const pre = wrapper?.querySelector('pre');

      if (pre?.textContent) {
        navigator.clipboard
          .writeText(pre.textContent)
          .then(() => {
            const originalText = target.innerText;
            target.innerText = 'Copied!';
            setTimeout(() => {
              target.innerText = originalText;
            }, 2000);
          })
          .catch((err) => {
            console.error('Failed to copy text: ', err);
          });
      }
    }
  }
}