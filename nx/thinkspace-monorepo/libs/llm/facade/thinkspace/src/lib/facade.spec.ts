import { describe, it, expect } from 'vitest';
import { create } from '@bufbuild/protobuf';
import { AvailableSpacesSchema } from '@org/llm-core-protos';
import { SpaceRestFacade, mapAvailableSpaces } from './facade';

describe('SpaceRestFacade', () => {
  it('maps AppConfig, AvailableSpaces, CreateSpaceRequest, ChatMetaList, CreateChatRequest, SpaceShortcutsCatalog, and SpaceSettings enum round-trip', () => {
    expect(
      SpaceRestFacade.parseAppConfig({
        supportedThinkStates: ['concept', 'golang', 'typescript'],
      })
    ).toEqual({
      supportedThinkStates: ['concept', 'golang', 'typescript'],
    });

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

    expect(
      SpaceRestFacade.buildCreateSpaceBody({
        name: '  Early Mediterranean  ',
        thinkState: ' concept ',
      })
    ).toEqual({
      name: 'Early Mediterranean',
      thinkState: 'concept',
    });

    expect(
      SpaceRestFacade.parseSpaceInfo({
        id: 'early-mediterranean',
        name: 'Early Mediterranean',
        isConfigured: true,
      })
    ).toEqual({
      id: 'early-mediterranean',
      name: 'Early Mediterranean',
      isConfigured: true,
    });

    expect(SpaceRestFacade.buildCreateChatBody('  Hurrian Hymn  ')).toEqual({
      name: 'Hurrian Hymn',
    });

    expect(
      SpaceRestFacade.buildCreateChatBody({
        name: '  Angular UI  ',
        sourceRoot: ' ng-ui ',
        activeThinkState: ' typescript ',
        focusPrompt: ' Place UI libs under libs/llm/ui ',
      })
    ).toEqual({
      name: 'Angular UI',
      sourceRoot: 'ng-ui',
      activeThinkState: 'typescript',
      focusPrompt: 'Place UI libs under libs/llm/ui',
    });

    const parsedChat = SpaceRestFacade.parseChatMeta({
      id: 'angular-ui',
      name: 'Angular UI',
      createdAt: '2026-12-18T10:00:00Z',
      sourceRoot: 'ng-ui',
      activeThinkState: 'typescript',
      activeBranch: 'main',
    });
    expect(parsedChat).toEqual({
      id: 'angular-ui',
      name: 'Angular UI',
      createdAt: '2026-12-18T10:00:00Z',
      sourceRoot: 'ng-ui',
      activeThinkState: 'typescript',
      activeBranch: 'main',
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
      sourceRoot: 'ng-ui',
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
    expect(catalog.sourceRoot).toBe('ng-ui');
    expect(catalog.defaultChallengeTrigger).toBe('on_demand');
    expect(catalog.defaultChallengeRetention).toBe('keep_on_fix');
    expect(catalog.commands?.[0].kind).toBe('template');
  });

  it('parses ThinkStateScaffoldPreview, builds SaveThinkStateConfigRequest body, and parses ContainerReadinessResponse with sourceRoot', () => {
    const preview = SpaceRestFacade.parseScaffoldPreview({
      spaceId: 'ts-space',
      sourceRoot: 'ng-ui',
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
    expect(preview.sourceRoot).toBe('ng-ui');
    expect(preview.defaultRuntime).toBe('container');
    expect(preview.spaceRuntime).toBe('local');
    expect(preview.localSafeMode).toBe(true);
    expect(preview.skippedInLocalSafeCommands).toEqual(['npx vitest run']);

    const saveBody = SpaceRestFacade.buildSaveThinkStateConfigBody({
      sourceRoot: 'ng-ui',
      configYaml: 'typescript:\n  version: 2\n',
      selectedRuntime: 'local',
      localSafeMode: true,
    });
    expect(saveBody).toMatchObject({
      sourceRoot: 'ng-ui',
      configYaml: 'typescript:\n  version: 2\n',
      selectedRuntime: 'RUNTIME_KIND_LOCAL',
      localSafeMode: true,
    });

    const readiness = SpaceRestFacade.parseContainerReadiness({
      spaceId: 'ts-space',
      sourceRoot: 'ng-ui',
      thinkState: 'typescript',
      ready: true,
      endpoint: '127.0.0.1:50051',
      message: 'Workbench container is ready.',
    });
    expect(readiness.sourceRoot).toBe('ng-ui');
    expect(readiness.ready).toBe(true);
    expect(readiness.endpoint).toBe('127.0.0.1:50051');
  });
});