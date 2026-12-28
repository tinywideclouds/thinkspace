import { ContextSource } from '@org/llm-domain-chat';

export interface BangProviderSpec {
  id: string;
  bang: string;
  aliases?: string[];
  label: string;
  badge: string;
  itemNoun?: string;
  notice?: string;
  allowEmptyQuery?: boolean;
  supportsWorkbenchPipe?: boolean;
  description: string;
  placeholder: string;
}

export interface BangAutocompleteItem {
  id: string;
  kind: string;
  title: string;
  url: string;
  retrievalUrl?: string;
  description?: string;
  thumbnailUrl?: string;
}

export interface BangQueryEvent {
  providerId: string;
  query: string;
}

export interface BangFilterContext {
  rawToken: string;
  provider: BangProviderSpec | null;
  query: string;
  pipeToWorkbench: boolean;
  pipePath?: string;
}

export interface StagedSourceSectionView {
  id: string;
  heading: string;
  level: number;
  estimatedTokens: number;
  uri: string;
}

export interface StagedSourceInspectionView {
  status: 'loading' | 'ready' | 'error';
  uri: string;
  tocUri?: string;
  fullUri?: string;
  title?: string;
  estimatedTokens?: number;
  softMaxTokens?: number;
  oversized?: boolean;
  warning?: string;
  sections?: ReadonlyArray<StagedSourceSectionView>;
}

export interface BangPipeRequestEvent {
  source: ContextSource;
  rawCommand?: string;
  path?: string;
  replaceStagedUrl?: string;
}

export const DEFAULT_BANG_PROVIDERS: ReadonlyArray<BangProviderSpec> = [
  {
    id: 'file',
    bang: '!f',
    aliases: ['!file', '!files'],
    label: 'Workbench Files',
    badge: '📄',
    itemNoun: 'workbench files',
    notice:
      'Searches files inside this ThinkSpace workbench only — use other commands for external sources or files outside the workbench.',
    allowEmptyQuery: true,
    supportsWorkbenchPipe: false,
    description:
      'Fuzzy-search files in the active ThinkSpace workbench by title, filename, path, or tags.',
    placeholder:
      'Type a title, filename, or topic in this workbench (e.g. !f death of unama)...',
  },
  {
    id: 'wikipedia',
    bang: '!w',
    aliases: ['!wiki', '!wikipedia'],
    label: 'Wikipedia',
    badge: 'W',
    itemNoun: 'articles',
    supportsWorkbenchPipe: true,
    description:
      'Search Wikipedia articles to attach as context or pipe into your workbench (`| wb`).',
    placeholder:
      'Type an article title (e.g. !w epic of gilgamesh, or add | wb to snapshot into workbench)...',
  },
  {
    id: 'gutenberg',
    bang: '!g',
    aliases: ['!pg', '!gutenberg'],
    label: 'Project Gutenberg',
    badge: '📖',
    itemNoun: 'books',
    supportsWorkbenchPipe: true,
    description:
      'Search 75,000+ public-domain books & primary sources with chapter slicing or `| wb` snapshotting.',
    placeholder:
      'Type a book title, author, or ID (e.g. !g frankenstein, or add | wb to snapshot)...',
  },
];

const ROOT_BANG_REGEX = /^!([a-zA-Z0-9_-]*)$/;
const PROVIDER_QUERY_REGEX = /^(!([a-zA-Z0-9_-]+))[ \t]+([^\r\n]*)$/;
const WORKBENCH_PIPE_SUFFIX_REGEX =
  /^(.*?)[ \t]*\|[ \t]*(?:wb|workbench)(?:[ \t]+([^\s|]+))?[ \t]*$/i;

export function extractWorkbenchPipeSuffix(rawQuery: string): {
  cleanQuery: string;
  pipeToWorkbench: boolean;
  pipePath?: string;
} {
  const match = WORKBENCH_PIPE_SUFFIX_REGEX.exec(rawQuery);
  if (!match) {
    return {
      cleanQuery: rawQuery.trimStart(),
      pipeToWorkbench: false,
    };
  }
  const cleanPath = (match[2] || '').trim();
  return {
    cleanQuery: (match[1] || '').trim(),
    pipeToWorkbench: true,
    ...(cleanPath ? { pipePath: cleanPath } : {}),
  };
}

export function normalizeBangToken(raw: string): string {
  const trimmed = (raw || '').trim().toLowerCase();
  if (!trimmed.startsWith('!')) {
    return '';
  }
  const slug = trimmed.slice(1).replace(/[^a-z0-9_-]/g, '');
  return slug ? `!${slug}` : '!';
}

export function findBangProvider(
  providers: ReadonlyArray<BangProviderSpec>,
  rawToken: string
): BangProviderSpec | null {
  const norm = normalizeBangToken(rawToken);
  if (!norm || norm === '!') {
    return null;
  }
  for (const p of providers) {
    if (normalizeBangToken(p.bang) === norm) {
      return p;
    }
    if ((p.aliases || []).some((a) => normalizeBangToken(a) === norm)) {
      return p;
    }
  }
  return null;
}

export function filterBangProviders(
  providers: ReadonlyArray<BangProviderSpec>,
  rawQuery: string
): BangProviderSpec[] {
  const q = (rawQuery || '').trim().toLowerCase().replace(/^!+/, '');
  if (!q) {
    return [...providers];
  }
  return providers.filter((p) => {
    const bareBang = p.bang.replace(/^!+/, '').toLowerCase();
    const aliases = (p.aliases || []).map((a) => a.replace(/^!+/, '').toLowerCase());
    return (
      bareBang.startsWith(q) ||
      aliases.some((a) => a.startsWith(q)) ||
      p.label.toLowerCase().includes(q)
    );
  });
}

export function resolveBangContext(
  providers: ReadonlyArray<BangProviderSpec>,
  rawInput: string
): BangFilterContext | null {
  if (!rawInput.startsWith('!')) {
    return null;
  }

  const providerMatch = PROVIDER_QUERY_REGEX.exec(rawInput);
  if (providerMatch) {
    const matched = findBangProvider(providers, providerMatch[1]);
    if (!matched) {
      return null;
    }
    const rawRest = providerMatch[3] || '';
    const parsedPipe =
      matched.supportsWorkbenchPipe !== false
        ? extractWorkbenchPipeSuffix(rawRest)
        : { cleanQuery: rawRest.trimStart(), pipeToWorkbench: false };

    return {
      rawToken: rawInput,
      provider: matched,
      query: parsedPipe.cleanQuery,
      pipeToWorkbench: parsedPipe.pipeToWorkbench,
      ...(parsedPipe.pipePath ? { pipePath: parsedPipe.pipePath } : {}),
    };
  }

  const rootMatch = ROOT_BANG_REGEX.exec(rawInput);
  if (!rootMatch) {
    return null;
  }

  return {
    rawToken: rootMatch[0],
    provider: null,
    query: rootMatch[1] || '',
    pipeToWorkbench: false,
  };
}

export function buildBangOptionDomId(listboxId: string, item: BangAutocompleteItem): string {
  const safeId = item.id.replace(/[^a-zA-Z0-9_-]/g, '-');
  return `${listboxId}-item-${safeId}`;
}

export function toContextSource(item: BangAutocompleteItem): ContextSource {
  const url = item.url.trim();
  const retrievalUrl = item.retrievalUrl?.trim() || url;
  return {
    kind: item.kind || 'wikipedia',
    title: item.title,
    url,
    retrievalUrl,
    ...(item.description ? { description: item.description } : {}),
  };
}

export function isPipeableContextSource(src: ContextSource): boolean {
  const kind = (src.kind || '').trim().toLowerCase();
  const url = (src.url || '').trim().toLowerCase();
  if (kind === 'file' || url.startsWith('fs://')) {
    return false;
  }
  return (
    kind === 'wikipedia' ||
    kind === 'gutenberg' ||
    url.startsWith('wiki://') ||
    url.startsWith('gutenberg://') ||
    url.includes('wikipedia.org/wiki/') ||
    url.includes('gutenberg.org/')
  );
}

function sanitizePathSlug(raw: string, lowercase: boolean): string {
  const src = lowercase ? (raw || '').trim().toLowerCase() : (raw || '').trim();
  let out = '';
  let lastDash = false;
  for (const ch of src) {
    if (/[a-zA-Z0-9]/.test(ch)) {
      out += ch;
      lastDash = false;
    } else if (!lastDash && out.length > 0) {
      out += '-';
      lastDash = true;
    }
  }
  return out.replace(/^-+|-+$/g, '');
}

function sanitizeWikiFilename(raw: string): string {
  let decoded = raw;
  try {
    decoded = decodeURIComponent(raw);
  } catch {
    decoded = raw;
  }
  const normalized = decoded.trim().replace(/\s+/g, '_');
  const cleaned = normalized
    .replace(/[^a-zA-Z0-9_-]/g, '_')
    .replace(/^[_-]+|[_-]+$/g, '');
  return cleaned || 'Article';
}

function stripKnownDocExt(raw: string): string {
  const lower = raw.toLowerCase();
  for (const ext of ['.md', '.xml', '.html']) {
    if (lower.endsWith(ext)) {
      return raw.slice(0, raw.length - ext.length);
    }
  }
  return raw;
}

/**
 * Mirrors Go's `llmcontent.suggestWorkbenchPath` so the Pipe Mode drawer and confirmation dialog
 * display the exact default destination path before the user confirms.
 */
export function suggestWorkbenchSnapshotPath(
  source: Pick<ContextSource, 'kind' | 'title' | 'url'>,
  explicitOverride?: string
): string {
  const trimmedOverride = (explicitOverride || '').trim().replace(/^\/+/, '');
  if (trimmedOverride) {
    return trimmedOverride;
  }

  const rawUrl = (source.url || '').trim();
  const baseTitle = (source.title || '').split(' · ')[0].trim();
  const [urlWithoutFrag, rawFrag = ''] = rawUrl.split('#');
  let decodedFrag = rawFrag;
  try {
    decodedFrag = decodeURIComponent(rawFrag);
  } catch {
    decodedFrag = rawFrag;
  }
  const fragSlug = sanitizePathSlug(decodedFrag, false);

  // 1. Wikipedia (`wiki://<lang>/<Slug>` or `https://<lang>.wikipedia.org/wiki/<Slug>`)
  const wikiSchemeMatch = /^wiki:\/\/([a-z0-9-]+)\/(.+)$/i.exec(urlWithoutFrag);
  const wikiWebMatch = /^https?:\/\/([a-z0-9-]+)(?:\.m)?\.wikipedia\.org\/wiki\/(.+)$/i.exec(
    urlWithoutFrag
  );
  if (wikiSchemeMatch || wikiWebMatch || source.kind === 'wikipedia') {
    const lang = sanitizePathSlug(
      wikiSchemeMatch?.[1] || wikiWebMatch?.[1] || 'en',
      true
    ) || 'en';
    const slugSource = stripKnownDocExt(
      wikiSchemeMatch?.[2] || wikiWebMatch?.[2] || baseTitle || 'Article'
    );
    const cleanSlug = sanitizeWikiFilename(slugSource);
    return fragSlug
      ? `references/wiki/${lang}/${cleanSlug}--${fragSlug}.md`
      : `references/wiki/${lang}/${cleanSlug}.md`;
  }

  // 2. Project Gutenberg (`gutenberg://<id>` or `https://www.gutenberg.org/ebooks/<id>`)
  const pgSchemeMatch = /^gutenberg:\/\/([^/?#]+)/i.exec(urlWithoutFrag);
  const pgWebMatch = /gutenberg\.org\/(?:ebooks|etext|cache\/epub)\/([0-9]+)/i.exec(
    urlWithoutFrag
  );
  if (pgSchemeMatch || pgWebMatch || source.kind === 'gutenberg') {
    const rawId = stripKnownDocExt(pgSchemeMatch?.[1] || pgWebMatch?.[1] || 'book');
    const idPart = sanitizePathSlug(rawId, true) || 'book';
    let titleSlug = sanitizePathSlug(baseTitle, true);
    if (titleSlug.length > 36) {
      titleSlug = titleSlug.slice(0, 36).replace(/-+$/g, '');
    }
    const folder =
      titleSlug && titleSlug !== idPart ? `${idPart}-${titleSlug}` : idPart;
    return fragSlug
      ? `references/gutenberg/${folder}/${fragSlug}.md`
      : `references/gutenberg/${folder}.md`;
  }

  const fallbackSlug = sanitizePathSlug(baseTitle || rawUrl, true) || 'snapshot';
  return `references/${fallbackSlug}.md`;
}

export function formatCompactTokens(tokens?: number): string {
  if (!tokens || tokens <= 0) {
    return '';
  }
  if (tokens >= 1000) {
    const k =
      tokens >= 10000 ? Math.round(tokens / 1000) : Math.round(tokens / 100) / 10;
    return `~${k}k tok`;
  }
  return `~${tokens} tok`;
}