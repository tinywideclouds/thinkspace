import { BranchJoinMode } from '../graph/graph.models';

export enum EscalationFlow {
  UNSPECIFIED = 0,
  AUTO = 1,
  FANOUT = 2,
  GUIDED_EPIC = 3,
  EPIC = 4,
}

export type ContextSourceKind = 'wikipedia' | 'web' | string;

export interface ContextSource {
  kind: ContextSourceKind;
  title: string;
  url: string;
  retrievalUrl: string;
  description?: string;
}

export interface UrlSourceStatus {
  url: string;
  title?: string;
  status?: string;
}

export interface CitationSpan {
  startIndex: number;
  endIndex: number;
  url: string;
  title?: string;
}

export interface SubmitPromptOptions {
  flowOverride?: EscalationFlow;
  targetFlow?: string;
  roleOverride?: string;
  additionalContext?: string;
  contextSources?: ContextSource[];
}

export interface StartAsideOptions {
  forkPoint?: string;
  initialPrompt?: string;
  contextSources?: ContextSource[];
}

export interface SubmitAsidePromptOptions {
  additionalContext?: string;
  contextSources?: ContextSource[];
}

export type AsideRejoinMode = BranchJoinMode;

export function parseContextSourcesMetadata(
  metadata?: Record<string, string> | null
): ContextSource[] {
  const raw = metadata?.['context_sources']?.trim();
  if (!raw) {
    return [];
  }
  try {
    const parsed = JSON.parse(raw);
    if (!Array.isArray(parsed)) {
      return [];
    }
    return parsed
      .filter((item) => Boolean(item && typeof item.url === 'string' && item.url.trim()))
      .map((item) => {
        const url = item.url.trim();
        const retrievalUrl =
          typeof item.retrievalUrl === 'string' && item.retrievalUrl.trim()
            ? item.retrievalUrl.trim()
            : url;
        return {
          kind: typeof item.kind === 'string' && item.kind.trim() ? item.kind.trim() : 'web',
          title: typeof item.title === 'string' ? item.title.trim() : '',
          url,
          retrievalUrl,
          ...(typeof item.description === 'string' && item.description.trim()
            ? { description: item.description.trim() }
            : {}),
        };
      });
  } catch {
    return [];
  }
}

export function parseUrlSourcesMetadata(
  metadata?: Record<string, string> | null
): UrlSourceStatus[] {
  const raw = metadata?.['url_sources']?.trim();
  if (!raw) {
    return [];
  }
  try {
    const parsed = JSON.parse(raw);
    if (!Array.isArray(parsed)) {
      return [];
    }
    return parsed
      .filter((item) => Boolean(item && typeof item.url === 'string' && item.url.trim()))
      .map((item) => ({
        url: item.url.trim(),
        ...(typeof item.title === 'string' && item.title.trim()
          ? { title: item.title.trim() }
          : {}),
        ...(typeof item.status === 'string' && item.status.trim()
          ? { status: item.status.trim() }
          : {}),
      }));
  } catch {
    return [];
  }
}

export function parseCitationsMetadata(
  metadata?: Record<string, string> | null
): CitationSpan[] {
  const raw = metadata?.['citations']?.trim();
  if (!raw) {
    return [];
  }
  try {
    const parsed = JSON.parse(raw);
    if (!Array.isArray(parsed)) {
      return [];
    }
    return parsed
      .filter(
        (item) =>
          Boolean(
            item &&
              typeof item.url === 'string' &&
              item.url.trim() &&
              typeof item.endIndex === 'number' &&
              item.endIndex > 0
          )
      )
      .map((item) => ({
        startIndex: typeof item.startIndex === 'number' && item.startIndex >= 0 ? item.startIndex : 0,
        endIndex: item.endIndex,
        url: item.url.trim(),
        ...(typeof item.title === 'string' && item.title.trim()
          ? { title: item.title.trim() }
          : {}),
      }));
  } catch {
    return [];
  }
}

export function parseShortcutEscalationFlow(raw?: string): EscalationFlow {
  switch ((raw || '').trim().toLowerCase()) {
    case 'auto':
      return EscalationFlow.AUTO;
    case 'fanout':
      return EscalationFlow.FANOUT;
    case 'guided_epic':
    case 'guided':
      return EscalationFlow.GUIDED_EPIC;
    case 'epic':
      return EscalationFlow.EPIC;
    default:
      return EscalationFlow.UNSPECIFIED;
  }
}

export function resolveTargetFlowName(
  rawTargetFlow?: string,
  flowOverride?: EscalationFlow
): string {
  const trimmed = (rawTargetFlow || '').trim();
  if (trimmed) {
    const lower = trimmed.toLowerCase();
    if (lower === 'auto') {
      return '';
    }
    if (lower === 'guided') {
      return 'guided_epic';
    }
    return trimmed;
  }

  switch (flowOverride) {
    case EscalationFlow.FANOUT:
      return 'fanout';
    case EscalationFlow.GUIDED_EPIC:
      return 'guided_epic';
    case EscalationFlow.EPIC:
      return 'epic';
    default:
      return '';
  }
}