import { describe, it, expect } from 'vitest';
import { create } from '@bufbuild/protobuf';
import { AvailableSpacesSchema } from '@org/llm-core-protos';
import { SpaceRestFacade, mapAvailableSpaces } from './facade';

describe('SpaceRestFacade', () => {
  it('maps AvailableSpaces proto and REST JSON, ChatMetaList, SpaceShortcutsCatalog, and SpaceSettings enum round-trip', () => {
    expect(
      mapAvailableSpaces(
        create(AvailableSpacesSchema, {
          spaces: [{ id: 'golang', name: 'Golang', isConfigured: true }],
        })
      )
    ).toEqual([{ id: 'golang', name: 'Golang', isConfigured: true }]);

    expect(
      SpaceRestFacade.parseSpaces({
        spaces: [{ id: 'golang', name: 'Golang', isConfigured: true }],
        unknownField: 123,
      })
    ).toEqual([{ id: 'golang', name: 'Golang', isConfigured: true }]);

    expect(SpaceRestFacade.buildCreateChatBody('  Hurrian Hymn  ')).toEqual({
      name: 'Hurrian Hymn',
    });

    const body = SpaceRestFacade.buildSpaceSettingsBody({
      reviewPolicy: { active: true, minTokens: 250, includePersona: true },
      workerReviewPolicy: { active: false, minTokens: 100, includePersona: false },
      llmFallback: { policy: 'lease', until: '2026-12-16T00:00:00Z' },
      allowGuidedEpic: true,
      allowAgenticEpic: true,
      guidedAutoContinueSeconds: 180,
      challengeTrigger: 'auto_before_review',
      challengeRetention: 'ephemeral',
      imagePolicy: 'on_approve',
    });
    const parsed = SpaceRestFacade.parseSpaceSettings(body);
    expect(parsed.guidedAutoContinueSeconds).toBe(180);
    expect(parsed.challengeTrigger).toBe('auto_before_review');
    expect(parsed.challengeRetention).toBe('ephemeral');
    expect(parsed.imagePolicy).toBe('on_approve');
    expect(parsed.llmFallback?.policy).toBe('lease');

    const catalog = SpaceRestFacade.parseSpaceShortcuts({
      thinkState: 'golang',
      hasChatRole: true,
      supportsChallenge: true,
      defaultChallengeTrigger: 'CHALLENGE_TRIGGER_ON_DEMAND',
      defaultChallengeRetention: 'CHALLENGE_RETENTION_KEEP_ON_FIX',
      commands: [
        {
          id: 'shortcut:audit',
          slash: '/audit',
          label: 'Audit',
          description: 'Audit tests',
          kind: 'COMPOSER_COMMAND_KIND_TEMPLATE',
        },
      ],
    });
    expect(catalog.defaultChallengeTrigger).toBe('on_demand');
    expect(catalog.defaultChallengeRetention).toBe('keep_on_fix');
    expect(catalog.commands?.[0].kind).toBe('template');
  });
});