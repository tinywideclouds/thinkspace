export interface CitationSpan { startIndex: number; endIndex: number; url: string; title?: string; } 

export interface UrlSourceStatus { url: string; title?: string; status?: string; }

export interface NumberedCitationSource {
  index: number;
  url: string;
  title: string;
  status?: string;
}

export interface FormattedCitationContent {
  markdown: string;
  sources: NumberedCitationSource[];
}

function isSafeHttpUrl(rawUrl: string): boolean {
  const trimmed = (rawUrl || '').trim();
  return /^https?:\/\//i.test(trimmed);
}

function escapeHtmlAttr(raw: string): string {
  return raw
    .replace(/&/g, '&amp;')
    .replace(/"/g, '&quot;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;');
}

export function deriveReadableSourceTitle(rawUrl: string, explicitTitle?: string): string {
  const cleanTitle = (explicitTitle || '').trim();
  if (cleanTitle) {
    return cleanTitle.replace(/\s*-\s*Wikipedia$/i, '').trim() || cleanTitle;
  }
  try {
    const parsed = new URL(rawUrl);
    const wikiMatch = /^\/wiki\/(.+)$/.exec(parsed.pathname);
    if (wikiMatch) {
      return decodeURIComponent(wikiMatch[1]).replace(/_/g, ' ');
    }
    return parsed.hostname.replace(/^www\./i, '');
  } catch {
    return rawUrl;
  }
}

/**
 * Builds a lookup table mapping UTF-8 byte offsets [0..totalBytes] to JS UTF-16 string indices,
 * snapping mid-codepoint offsets cleanly to the end of that codepoint.
 */
export function buildUtf8ByteToCharTable(text: string): number[] {
  const encoder = new TextEncoder();
  const table: number[] = [0];
  let i = 0;

  while (i < text.length) {
    const codePoint = text.codePointAt(i);
    if (codePoint === undefined) {
      break;
    }
    const charUnitLen = codePoint > 0xffff ? 2 : 1;
    const symbol = text.slice(i, i + charUnitLen);
    const byteLen = encoder.encode(symbol).length;
    const nextCharIdx = i + charUnitLen;
    for (let b = 0; b < byteLen; b++) {
      table.push(nextCharIdx);
    }
    i = nextCharIdx;
  }

  return table;
}

function computeFencedCodeRanges(text: string): Array<[number, number]> {
  const ranges: Array<[number, number]> = [];
  const fenceRegex = /```[\s\S]*?(?:```|$)/g;
  let match: RegExpExecArray | null = fenceRegex.exec(text);
  while (match !== null) {
    ranges.push([match.index, match.index + match[0].length]);
    match = fenceRegex.exec(text);
  }
  return ranges;
}

function isInsideRanges(pos: number, ranges: ReadonlyArray<[number, number]>): boolean {
  return ranges.some(([start, end]) => pos > start && pos < end);
}

/**
 * Nudges an insertion index past immediately adjacent closing inline Markdown delimiters
 * (`**`, `*`, `_`, `` ` ``) so `<sup>` never splits a closing emphasis token.
 */
function snapSafeMarkdownInsertionIndex(text: string, rawPos: number): number {
  let pos = Math.max(0, Math.min(text.length, rawPos));
  while (pos < text.length && (text[pos] === '*' || text[pos] === '_' || text[pos] === '`')) {
    pos++;
  }
  return pos;
}

export function buildNumberedCitationSources(
  urlSources: ReadonlyArray<UrlSourceStatus>,
  citations: ReadonlyArray<CitationSpan>
): NumberedCitationSource[] {
  const byUrl = new Map<string, NumberedCitationSource>();

  const upsert = (rawUrl: string, title?: string, status?: string): void => {
    const url = (rawUrl || '').trim();
    if (!isSafeHttpUrl(url)) {
      return;
    }
    const existing = byUrl.get(url);
    if (existing) {
      if ((!existing.title || existing.title === url) && title && title.trim()) {
        existing.title = deriveReadableSourceTitle(url, title);
      }
      if (!existing.status && status && status.trim()) {
        existing.status = status.trim();
      }
      return;
    }

    byUrl.set(url, {
      index: byUrl.size + 1,
      url,
      title: deriveReadableSourceTitle(url, title),
      ...(status?.trim() ? { status: status.trim() } : {}),
    });
  };

  for (const s of urlSources) {
    upsert(s.url, s.title, s.status);
  }
  for (const c of citations) {
    upsert(c.url, c.title);
  }

  return Array.from(byUrl.values());
}

/**
 * Injects deduplicated superscript `[1]` citation anchor pills into raw Markdown at UTF-8 byte `endIndex` positions.
 */
export function injectCitationSuperscripts(
  rawMarkdown: string,
  citations: ReadonlyArray<CitationSpan>,
  urlSources: ReadonlyArray<UrlSourceStatus> = [],
  highlightedSourceIndex: number | null = null
): FormattedCitationContent {
  const sources = buildNumberedCitationSources(urlSources, citations);
  if (!rawMarkdown || citations.length === 0 || sources.length === 0) {
    return { markdown: rawMarkdown || '', sources };
  }

  const sourceByUrl = new Map<string, NumberedCitationSource>(
    sources.map((s) => [s.url, s])
  );
  const byteTable = buildUtf8ByteToCharTable(rawMarkdown);
  const maxByte = byteTable.length - 1;
  const codeRanges = computeFencedCodeRanges(rawMarkdown);

  const groupedByPos = new Map<number, Set<number>>();
  for (const span of citations) {
    const src = sourceByUrl.get((span.url || '').trim());
    if (!src || span.endIndex <= 0) {
      continue;
    }
    const clampedByte = Math.max(0, Math.min(maxByte, span.endIndex));
    const charPos = byteTable[clampedByte] ?? rawMarkdown.length;
    if (isInsideRanges(charPos, codeRanges)) {
      continue;
    }
    const safePos = snapSafeMarkdownInsertionIndex(rawMarkdown, charPos);
    const indexSet = groupedByPos.get(safePos);
    if (indexSet) {
      indexSet.add(src.index);
    } else {
      groupedByPos.set(safePos, new Set<number>([src.index]));
    }
  }

  if (groupedByPos.size === 0) {
    return { markdown: rawMarkdown, sources };
  }

  const sourceByIndex = new Map<number, NumberedCitationSource>(
    sources.map((s) => [s.index, s])
  );
  const sortedPositions = Array.from(groupedByPos.keys()).sort((a, b) => b - a);

  let annotated = rawMarkdown;
  for (const pos of sortedPositions) {
    const posSet = groupedByPos.get(pos);
    if (!posSet) {
      continue;
    }
    const indices = Array.from(posSet).sort((a, b) => a - b);
    const pillsHtml = indices
      .map((idx): string | null => {
        const src = sourceByIndex.get(idx);
        if (!src) {
          return null;
        }
        const href = escapeHtmlAttr(src.url);
        const title = escapeHtmlAttr(src.title);
        const isHighlighted = highlightedSourceIndex === idx;
        const colorClasses = isHighlighted
          ? 'bg-sky-600 text-white border-sky-600 citation-pill-highlighted'
          : 'bg-sky-100 text-sky-800 border-sky-200 hover:bg-sky-600 hover:text-white hover:border-sky-600';
        return `<sup class="citation-sup ml-0.5 leading-none align-super"><a class="citation-pill inline-block px-1.5 py-px rounded-full border font-mono text-[0.72em] font-bold leading-tight no-underline transition-colors ${colorClasses}" href="${href}" target="_blank" rel="noopener noreferrer" title="${title}" data-source-index="${idx}">[${idx}]</a></sup>`;
      })
      .filter((pill): pill is string => pill !== null)
      .join('');

    if (pillsHtml) {
      annotated = annotated.slice(0, pos) + pillsHtml + annotated.slice(pos);
    }
  }

  return { markdown: annotated, sources };
}