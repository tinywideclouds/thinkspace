import { describe, it, expect } from 'vitest';
import { create } from '@bufbuild/protobuf';
import { AvailableSpacesSchema } from '@org/llm-core-protos';
import { SpaceRestFacade, mapAvailableSpaces } from './facade';

describe('SpaceRestFacade', () => {
  it('maps AvailableSpaces proto and REST JSON, ChatMetaList, and SpaceSettings round-trip', () => {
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
      allowGuidedEpic: true,
      allowAgenticEpic: true,
      guidedAutoContinueSeconds: 180,
      challengeTrigger: 'auto_before_review',
      challengeRetention: 'ephemeral',
    });
    const parsed = SpaceRestFacade.parseSpaceSettings(body);
    expect(parsed.guidedAutoContinueSeconds).toBe(180);
    expect(parsed.challengeTrigger).toBe('auto_before_review');
  });
});