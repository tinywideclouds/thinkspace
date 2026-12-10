import { describe, it, expect } from 'vitest';
import { EscalationFlow as ProtoEscalationFlow } from '@org/llm-core-protos';
import {
  buildSubmitPromptEvent,
  mapEscalationFlowFromProto,
  mapEscalationFlowToProto,
} from './turns.mapper';
import {
  EscalationFlow,
  parseCitationsMetadata,
  parseContextSourcesMetadata,
  parseShortcutEscalationFlow,
  parseUrlSourcesMetadata,
  resolveTargetFlowName,
} from './turns.models';

describe('turns.mapper', () => {
  it('maps EscalationFlow enums bidirectionally without unsafe casts', () => {
    expect(mapEscalationFlowFromProto(ProtoEscalationFlow.UNSPECIFIED)).toBe(
      EscalationFlow.UNSPECIFIED
    );
    expect(mapEscalationFlowFromProto(ProtoEscalationFlow.AUTO)).toBe(EscalationFlow.AUTO);
    expect(mapEscalationFlowFromProto(ProtoEscalationFlow.FANOUT)).toBe(EscalationFlow.FANOUT);
    expect(mapEscalationFlowFromProto(ProtoEscalationFlow.GUIDED_EPIC)).toBe(
      EscalationFlow.GUIDED_EPIC
    );
    expect(mapEscalationFlowFromProto(ProtoEscalationFlow.EPIC)).toBe(EscalationFlow.EPIC);

    expect(mapEscalationFlowToProto(EscalationFlow.UNSPECIFIED)).toBe(
      ProtoEscalationFlow.UNSPECIFIED
    );
    expect(mapEscalationFlowToProto(EscalationFlow.AUTO)).toBe(ProtoEscalationFlow.AUTO);
    expect(mapEscalationFlowToProto(EscalationFlow.FANOUT)).toBe(ProtoEscalationFlow.FANOUT);
    expect(mapEscalationFlowToProto(EscalationFlow.GUIDED_EPIC)).toBe(
      ProtoEscalationFlow.GUIDED_EPIC
    );
    expect(mapEscalationFlowToProto(EscalationFlow.EPIC)).toBe(ProtoEscalationFlow.EPIC);
  });

  it('normalizes shortcut flow strings and arbitrary registry targetFlow IDs', () => {
    expect(parseShortcutEscalationFlow('auto')).toBe(EscalationFlow.AUTO);
    expect(parseShortcutEscalationFlow('fanout')).toBe(EscalationFlow.FANOUT);
    expect(parseShortcutEscalationFlow('guided_epic')).toBe(EscalationFlow.GUIDED_EPIC);
    expect(parseShortcutEscalationFlow('guided')).toBe(EscalationFlow.GUIDED_EPIC);
    expect(parseShortcutEscalationFlow('epic')).toBe(EscalationFlow.EPIC);
    expect(parseShortcutEscalationFlow('unknown')).toBe(EscalationFlow.UNSPECIFIED);
    expect(parseShortcutEscalationFlow(undefined)).toBe(EscalationFlow.UNSPECIFIED);

    expect(resolveTargetFlowName('auto')).toBe('');
    expect(resolveTargetFlowName('guided')).toBe('guided_epic');
    expect(resolveTargetFlowName('audit_race')).toBe('audit_race');
    expect(resolveTargetFlowName(undefined, EscalationFlow.EPIC)).toBe('epic');
  });

  it('builds SubmitPrompt WSEvent with defaults, overrides, and bang contextSources', () => {
    const basic = buildSubmitPromptEvent('Hello', 'golang', 'chat-1');
    expect(basic.payload.case).toBe('submitPrompt');
    if (basic.payload.case === 'submitPrompt') {
      expect(basic.payload.value.text).toBe('Hello');
      expect(basic.payload.value.spaceId).toBe('golang');
      expect(basic.payload.value.chatId).toBe('chat-1');
      expect(basic.payload.value.flowOverride).toBe(ProtoEscalationFlow.UNSPECIFIED);
      expect(basic.payload.value.targetFlow).toBe('');
      expect(basic.payload.value.roleOverride).toBe('');
      expect(basic.payload.value.additionalContext).toBe('');
      expect(basic.payload.value.contextSources).toEqual([]);
    }

    const overridden = buildSubmitPromptEvent('Audit tests', 'golang', 'chat-1', {
      flowOverride: EscalationFlow.GUIDED_EPIC,
      roleOverride: 'manager',
      additionalContext: 'Focus on turn package',
      contextSources: [
        {
          kind: 'wikipedia',
          title: 'Epic of Gilgamesh',
          url: 'https://en.wikipedia.org/wiki/Epic_of_Gilgamesh',
          retrievalUrl: 'https://en.wikipedia.org/api/rest_v1/page/html/Epic_of_Gilgamesh',
          description: 'Epic poem from ancient Mesopotamia',
        },
      ],
    });
    expect(overridden.payload.case).toBe('submitPrompt');
    if (overridden.payload.case === 'submitPrompt') {
      expect(overridden.payload.value.flowOverride).toBe(ProtoEscalationFlow.GUIDED_EPIC);
      expect(overridden.payload.value.targetFlow).toBe('guided_epic');
      expect(overridden.payload.value.roleOverride).toBe('manager');
      expect(overridden.payload.value.additionalContext).toBe('Focus on turn package');
      expect(overridden.payload.value.contextSources).toHaveLength(1);
      expect(overridden.payload.value.contextSources[0]).toMatchObject({
        kind: 'wikipedia',
        title: 'Epic of Gilgamesh',
        url: 'https://en.wikipedia.org/wiki/Epic_of_Gilgamesh',
        retrievalUrl: 'https://en.wikipedia.org/api/rest_v1/page/html/Epic_of_Gilgamesh',
      });
    }
  });

  it('parses context_sources (defaulting retrievalUrl to url), url_sources, and citations metadata safely', () => {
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
});