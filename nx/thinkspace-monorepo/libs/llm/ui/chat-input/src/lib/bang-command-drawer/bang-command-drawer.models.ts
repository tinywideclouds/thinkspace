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
    description: 'Search Wikipedia articles and attach URL context with inline citations.',
    placeholder: 'Type an article title (e.g. !w the epic of gilgamesh)...',
  },
];

const ROOT_BANG_REGEX = /^!([a-zA-Z0-9_-]*)$/;
const PROVIDER_QUERY_REGEX = /^(!([a-zA-Z0-9_-]+))[ \t]+([^\r\n]*)$/;

export function normalizeBangToken(raw: string): string {
  const trimmed = (raw || '').trim().toLowerCase();
  if (!trimmed.startsWith('!')) {
    return '';
  }
  const slug = trimmed
    .slice(1)
    .replace(/[^a-z0-9_-]/g, '');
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
    return {
      rawToken: rawInput,
      provider: matched,
      query: (providerMatch[3] || '').trimStart(),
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