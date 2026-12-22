import { describe, it, expect } from 'vitest';
import {
  EscalationFlow,
  deriveDigestHeading,
  normalizeScaffoldDecision,
  parseAsideStatusMetadata,
  parseCitationsMetadata,
  parseContextSourcesMetadata,
  parseShortcutEscalationFlow,
  parseUrlSourcesMetadata,
  resolveTargetFlowName,
} from './models';

describe('llm-domain-chat models helpers', () => {
  it('derives clean TOC headings from explicit title, summary clause, or tags', () => {
    expect(
      deriveDigestHeading({
        title: 'Hittite Decipherment',
        summary: 'Discussed Bedrich Hrozny',
        tags: ['hittites'],
      })
    ).toBe('Hittite Decipherment');

    expect(
      deriveDigestHeading({
        summary:
          "Discussed Bedřich Hrozný's 1915 decipherment of Hittite using Indo-European cognates.",
        tags: ['hittites', 'linguistics'],
      })
    ).toBe("Bedřich Hrozný's 1915 decipherment of Hittite using…");

    expect(
      deriveDigestHeading({
        summary: '',
        tags: ['hittites', 'archives'],
      })
    ).toBe('Hittites · Archives');
  });

  it('parses aside_status, context_sources, url_sources, and citations metadata safely', () => {
    expect(parseAsideStatusMetadata({ aside_status: 'open' })).toBe('open');
    expect(parseAsideStatusMetadata({ aside_status: ' SEALED ' })).toBe('sealed');
    expect(parseAsideStatusMetadata({ aside_status: 'ignored' })).toBe('ignored');
    expect(parseAsideStatusMetadata(undefined)).toBe('ignored');

    expect(
      parseContextSourcesMetadata({
        context_sources: JSON.stringify([
          {
            kind: 'wikipedia',
            title: 'Epic of Gilgamesh',
            url: 'https://en.wikipedia.org/wiki/Epic_of_Gilgamesh',
          },
        ]),
      })
    ).toEqual([
      {
        kind: 'wikipedia',
        title: 'Epic of Gilgamesh',
        url: 'https://en.wikipedia.org/wiki/Epic_of_Gilgamesh',
        retrievalUrl: 'https://en.wikipedia.org/wiki/Epic_of_Gilgamesh',
      },
    ]);

    expect(
      parseUrlSourcesMetadata({
        url_sources: JSON.stringify([
          {
            url: 'https://en.wikipedia.org/wiki/Epic_of_Gilgamesh',
            title: 'Epic of Gilgamesh',
            status: 'URL_RETRIEVAL_STATUS_SUCCESS',
          },
        ]),
      })
    ).toHaveLength(1);

    expect(
      parseCitationsMetadata({
        citations: JSON.stringify([
          {
            startIndex: 0,
            endIndex: 31,
            url: 'https://en.wikipedia.org/wiki/Epic_of_Gilgamesh',
            title: 'Epic of Gilgamesh',
          },
        ]),
      })
    ).toEqual([
      {
        startIndex: 0,
        endIndex: 31,
        url: 'https://en.wikipedia.org/wiki/Epic_of_Gilgamesh',
        title: 'Epic of Gilgamesh',
      },
    ]);

    expect(parseContextSourcesMetadata({ context_sources: '{corrupt' })).toEqual([]);
    expect(parseUrlSourcesMetadata(undefined)).toEqual([]);
    expect(parseCitationsMetadata({})).toEqual([]);
  });

  it('normalizes shortcut flow strings, targetFlow names, and scaffold decisions', () => {
    expect(parseShortcutEscalationFlow('auto')).toBe(EscalationFlow.AUTO);
    expect(parseShortcutEscalationFlow('fanout')).toBe(EscalationFlow.FANOUT);
    expect(parseShortcutEscalationFlow('guided')).toBe(EscalationFlow.GUIDED_EPIC);
    expect(parseShortcutEscalationFlow('epic')).toBe(EscalationFlow.EPIC);
    expect(parseShortcutEscalationFlow('unknown')).toBe(EscalationFlow.UNSPECIFIED);

    expect(resolveTargetFlowName('auto')).toBe('');
    expect(resolveTargetFlowName('guided')).toBe('guided_epic');
    expect(resolveTargetFlowName('audit_race')).toBe('audit_race');
    expect(resolveTargetFlowName(undefined, EscalationFlow.EPIC)).toBe('epic');

    expect(normalizeScaffoldDecision(true)).toEqual({ approved: true });
    expect(
      normalizeScaffoldDecision({
        approved: true,
        selectedRuntime: 'local',
        localVerify: 'none',
        customConfigYaml: '  ',
        prepareContainerInBackground: true,
      })
    ).toEqual({
      approved: true,
      selectedRuntime: 'local',
      localVerify: 'none',
      prepareContainerInBackground: true,
    });
  });
});