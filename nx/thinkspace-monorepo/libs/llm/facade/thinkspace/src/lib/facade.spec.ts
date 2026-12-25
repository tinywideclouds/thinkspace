import { describe, it, expect } from 'vitest';
import { create } from '@bufbuild/protobuf';
import { AvailableSpacesSchema } from '@org/llm-core-protos';
import { SpaceRestFacade, mapAvailableSpaces } from './facade';

describe('SpaceRestFacade', () => {
  it('maps AppConfig, AvailableSpaces, CreateSpaceRequest, ChatMetaList, CreateChatRequest, SpaceModelsCatalog, SpaceShortcutsCatalog, and SpaceSettings enum round-trip', () => {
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

    const modelsCatalog = SpaceRestFacade.parseSpaceModels({
      defaultRouter: 'deterministic',
      availableModels: [
        {
          id: 'chat',
          family: 'gemini',
          name: 'gemini-4-neon',
          description: 'Balanced conversational reasoning',
        },
        {
          id: 'deep',
          family: 'gemini',
          name: 'gemini-4-carbon',
          description: 'Deep architectural synthesis',
        },
      ],
    });
    expect(modelsCatalog).toEqual({
      defaultRouter: 'deterministic',
      availableModels: [
        {
          id: 'chat',
          family: 'gemini',
          name: 'gemini-4-neon',
          description: 'Balanced conversational reasoning',
        },
        {
          id: 'deep',
          family: 'gemini',
          name: 'gemini-4-carbon',
          description: 'Deep architectural synthesis',
        },
      ],
    });
    expect(SpaceRestFacade.parseSpaceModels({})).toEqual({
      defaultRouter: 'off',
      availableModels: [],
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

  it('parses ThinkStateScaffoldSpec, builds SaveThinkStateConfigRequest body, and parses ContainerReadinessResponse with alignment state & requirements', () => {
    const spec = SpaceRestFacade.parseScaffoldSpec({
      spaceId: 'ts-space',
      sourceRoot: 'ng-ui',
      thinkState: 'typescript',
      hasToolchain: true,
      recommendedRuntime: 'RUNTIME_KIND_CONTAINER',
      currentRootRuntime: 'RUNTIME_KIND_LOCAL',
      recommendedLocalVerify: 'LOCAL_VERIFY_LEVEL_SAFE',
      currentLocalVerify: 'LOCAL_VERIFY_LEVEL_NONE',
      scaffoldDirectories: ['src', 'docs'],
      configTargetPath: '/root/ts-space/chats/configs/typescript.yaml',
      configExistsOnDisk: true,
      configYaml: 'typescript:\n  version: 3\n',
      defaultConfigYaml: 'typescript:\n  version: 3\n',
      container: {
        supported: true,
        state: 'CONTAINER_PROFILE_STATE_NEEDS_PROVISION',
        ready: true,
        image: 'thinkspace/typescript-plugin:latest',
        supportsChallenge: true,
        requirements: [
          {
            id: 'docker',
            name: 'Docker Engine',
            satisfied: true,
            detail: 'Docker 27.4.0',
          },
        ],
        activeCommands: ['npx tsc --noEmit', 'npx vitest run'],
      },
      localProfiles: [
        {
          level: 'LOCAL_VERIFY_LEVEL_NONE',
          ready: true,
          supportsChallenge: false,
          activeCommands: [],
          skippedCommands: ['npx tsc --noEmit', 'npx vitest run'],
        },
        {
          level: 'LOCAL_VERIFY_LEVEL_SAFE',
          ready: true,
          supportsChallenge: false,
          requirements: [
            {
              id: 'tsc',
              name: 'TypeScript Compiler',
              satisfied: true,
              detail: 'Version 5.8.2',
            },
          ],
          activeCommands: ['npx tsc --noEmit'],
          skippedCommands: ['npx vitest run'],
        },
      ],
    });

    expect(spec.sourceRoot).toBe('ng-ui');
    expect(spec.hasToolchain).toBe(true);
    expect(spec.recommendedRuntime).toBe('container');
    expect(spec.currentRootRuntime).toBe('local');
    expect(spec.recommendedLocalVerify).toBe('safe');
    expect(spec.currentLocalVerify).toBe('none');
    expect(spec.container.state).toBe('needs_provision');
    expect(spec.localProfiles).toHaveLength(2);
    expect(spec.localProfiles[1].level).toBe('safe');
    expect(spec.localProfiles[1].skippedCommands).toEqual(['npx vitest run']);

    const saveBody = SpaceRestFacade.buildSaveThinkStateConfigBody({
      sourceRoot: 'ng-ui',
      selectedRuntime: 'local',
      localVerify: 'none',
      configYaml: 'typescript:\n  version: 3\n',
    });
    expect(saveBody).toMatchObject({
      sourceRoot: 'ng-ui',
      selectedRuntime: 'RUNTIME_KIND_LOCAL',
      localVerify: 'LOCAL_VERIFY_LEVEL_NONE',
      configYaml: 'typescript:\n  version: 3\n',
    });

    const readiness = SpaceRestFacade.parseContainerReadiness({
      spaceId: 'ts-space',
      sourceRoot: 'ng-ui',
      thinkState: 'typescript',
      ready: false,
      state: 'CONTAINER_PROFILE_STATE_MISALIGNED',
      endpoint: '127.0.0.1:50051',
      message: 'Container image is missing vitest.',
      requirements: [
        {
          id: 'vitest',
          name: 'Vitest',
          satisfied: false,
          detail: 'not found',
          installHint: 'rebuild plugin image',
        },
      ],
    });
    expect(readiness.sourceRoot).toBe('ng-ui');
    expect(readiness.ready).toBe(false);
    expect(readiness.state).toBe('misaligned');
    expect(readiness.requirements).toHaveLength(1);
    expect(readiness.requirements[0].installHint).toBe('rebuild plugin image');
  });
});