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

  it('parses ThinkStateScaffoldPreview, builds SaveThinkStateConfigRequest body, and parses ContainerReadinessResponse', () => {
    const preview = SpaceRestFacade.parseScaffoldPreview({
      spaceId: 'ts-space',
      thinkState: 'typescript',
      defaultRuntime: 'RUNTIME_KIND_CONTAINER',
      spaceRuntime: 'RUNTIME_KIND_LOCAL',
      localSafeMode: true,
      scaffoldDirectories: ['src', 'docs'],
      configTargetPath: '/root/ts-space/chats/configs/typescript.yaml',
      configExistsOnDisk: true,
      configYaml: 'typescript:\n  version: 2\n',
      defaultConfigYaml: 'typescript:\n  version: 2\n',
      verifyCommands: ['npx tsc --noEmit', 'npx vitest run'],
      localSafeVerifyCommands: ['npx tsc --noEmit'],
      skippedInLocalSafeCommands: ['npx vitest run'],
      dockerAvailable: true,
    });
    expect(preview.defaultRuntime).toBe('container');
    expect(preview.spaceRuntime).toBe('local');
    expect(preview.localSafeMode).toBe(true);
    expect(preview.skippedInLocalSafeCommands).toEqual(['npx vitest run']);

    const saveBody = SpaceRestFacade.buildSaveThinkStateConfigBody({
      configYaml: 'typescript:\n  version: 2\n',
      selectedRuntime: 'local',
      localSafeMode: true,
    });
    expect(saveBody).toMatchObject({
      configYaml: 'typescript:\n  version: 2\n',
      selectedRuntime: 'RUNTIME_KIND_LOCAL',
      localSafeMode: true,
    });

    const readiness = SpaceRestFacade.parseContainerReadiness({
      spaceId: 'ts-space',
      thinkState: 'typescript',
      ready: true,
      endpoint: '127.0.0.1:50051',
      message: 'Workbench container is ready.',
    });
    expect(readiness.ready).toBe(true);
    expect(readiness.endpoint).toBe('127.0.0.1:50051');
  });
});