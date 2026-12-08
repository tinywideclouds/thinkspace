import { describe, it, expect } from 'vitest';
import { RestFacade } from './rest.facade';

describe('RestFacade (Protobuf REST Codecs)', () => {
  it('parses AvailableSpaces, ChatMetaList, and builds CreateChatRequest', () => {
    const spaces = RestFacade.parseSpaces({
      spaces: [{ id: 'golang', name: 'Golang', isConfigured: true }],
      unknownServerField: true,
    });
    expect(spaces).toEqual([{ id: 'golang', name: 'Golang', isConfigured: true }]);

    const chats = RestFacade.parseChatList({
      chats: [
        {
          id: 'shuruppak',
          name: 'Instructions of Shuruppak',
          createdAt: '2026-12-08T09:00:00Z',
          activeThinkState: 'concept',
        },
      ],
    });
    expect(chats).toEqual([
      {
        id: 'shuruppak',
        name: 'Instructions of Shuruppak',
        createdAt: '2026-12-08T09:00:00Z',
      },
    ]);

    expect(RestFacade.buildCreateChatBody('  Hurrian Hymn  ')).toEqual({
      name: 'Hurrian Hymn',
    });
  });

  it('round-trips SpaceSettings and parses SpaceShortcutsCatalog', () => {
    const body = RestFacade.buildSpaceSettingsBody({
      reviewPolicy: { active: true, minTokens: 250, includePersona: true },
      workerReviewPolicy: { active: false, minTokens: 100, includePersona: false },
      bundle: { maxWorkingMemoryEvents: 40, includeMapbookOnBoot: true },
      llmFallback: { policy: 'lease', until: '2026-12-09T00:00:00Z' },
      allowGuidedEpic: true,
      allowAgenticEpic: true,
      guidedAutoContinueSeconds: 180,
      challengeTrigger: 'auto_before_review',
      challengeRetention: 'ephemeral',
      imagePolicy: 'on_approve',
    });

    const parsed = RestFacade.parseSpaceSettings(body);
    expect(parsed.reviewPolicy.minTokens).toBe(250);
    expect(parsed.allowAgenticEpic).toBe(true);
    expect(parsed.guidedAutoContinueSeconds).toBe(180);
    expect(parsed.challengeTrigger).toBe('auto_before_review');
    expect(parsed.challengeRetention).toBe('ephemeral');
    expect(parsed.imagePolicy).toBe('on_approve');
    expect(parsed.llmFallback).toEqual({ policy: 'lease', until: '2026-12-09T00:00:00Z' });

    const catalog = RestFacade.parseSpaceShortcuts({
      thinkState: 'golang',
      hasChatRole: true,
      supportsChallenge: true,
      defaultChallengeTrigger: 'on_demand',
      defaultChallengeRetention: 'keep_on_fix',
      shortcuts: [{ id: 'audit', label: 'Audit', prompt: 'Audit tests' }],
      commands: [
        {
          id: 'role:architect',
          slash: '/architect',
          aliases: ['/plan'],
          label: 'Architect',
          description: 'Lead Architect',
          kind: 'mode',
          role: 'manager',
          requireArg: true,
        },
      ],
    });
    expect(catalog.hasChatRole).toBe(true);
    expect(catalog.supportsChallenge).toBe(true);
    expect(catalog.commands?.[0].aliases).toEqual(['/plan']);
  });

  it('parses GraphEventList (preserving flow_execution and candidate_resolution), DigestList, and mutation bodies', () => {
    const events = RestFacade.parseGraphEvents({
      events: [
        {
          id: 'ev-1',
          timestamp: '2026-12-08T09:00:00Z',
          message: { type: 'PROMPT', text: 'Translate Shuruppak' },
        },
        {
          id: 'ev-flow',
          timestamp: '2026-12-08T09:01:00Z',
          flowExecution: {
            flowId: 'flow-1',
            taskId: 'chat-1',
            task: 'Write 3-part edition',
            status: 'FLOW_STATUS_COMPLETED',
            summary: 'Accepted 1 candidate branch(es) via manual review.',
            agents: [],
          },
        },
      ],
    });
    expect(events).toHaveLength(2);
    expect(events[0].type).toBe('prompt');
    expect(events[1].type).toBe('flow_execution');

    const digests = RestFacade.parseDigestList({
      digests: [
        {
          id: 'd-1',
          title: 'Abu Salabikh Tablets',
          summary: 'Early Dynastic witnesses.',
          isSticky: true,
          tags: ['sumerian'],
          summarizedEvents: ['ev-1'],
        },
      ],
    });
    expect(digests[0].isSticky).toBe(true);
    expect(digests[0].title).toBe('Abu Salabikh Tablets');

    expect(RestFacade.buildPinEventBody({ pinUi: true, pinContext: true })).toEqual({
      pinUi: true,
      pinContext: true,
    });
    expect(RestFacade.buildPatchDigestBody({ isSticky: true })).toEqual({
      isSticky: true,
    });
  });

  it('parses WorkbenchStatus, WorkbenchTree (protojson int64 strings), FilePreview, CandidateDiffResponse, and RecipeInspectionResponse', () => {
    const status = RestFacade.parseWorkbenchStatus({
      baseBranch: 'main',
      currentRef: 'candidate/cand-1',
      isPreview: true,
      previewCandidateId: 'cand-1',
      branches: ['main'],
      activeCandidates: ['cand-1'],
    });
    expect(status.isPreview).toBe(true);

    // protojson serializes int64 (size_bytes) as string on the wire
    const entries = RestFacade.parseWorkbenchTree({
      ref: 'main',
      entries: [{ path: 'sumerian/part-1.md', name: 'part-1.md', isDir: false, sizeBytes: '4096' }],
    });
    expect(entries).toEqual([
      {
        path: 'sumerian/part-1.md',
        name: 'part-1.md',
        isDir: false,
        sizeBytes: 4096,
        ref: 'main',
      },
    ]);

    const preview = RestFacade.parseFilePreview({
      path: 'sumerian/part-1.md',
      ref: 'main',
      content: '# Shuruppak',
      sizeBytes: '11',
      language: 'markdown',
    });
    expect(preview.sizeBytes).toBe(11);

    const diff = RestFacade.parseCandidateDiff({
      candidateId: 'cand-1',
      baseBranch: 'main',
      diff: '+line',
      files: [{ path: 'sumerian/part-1.md', oldPath: 'draft.md', status: 'renamed', additions: 5 }],
    });
    expect(diff.files[0].oldPath).toBe('draft.md');

    const recipeCmp = RestFacade.parseRecipeInspection({
      mode: 'compare',
      recipe: {
        id: 'rec-1',
        targetNodeId: 'node-1',
        subGraphName: 'main',
        role: 'manager',
        model: 'gemini-4-carbon',
        thinkState: 'concept',
        tokenSummary: { totalTokens: 512 },
      },
      asSent: {
        persona: 'Sumerian scholar',
        catalyst: { role: 'user', content: 'Translate' },
      },
      delta: { identical: true },
    });
    expect(recipeCmp.recipe.tokenSummary.totalTokens).toBe(512);
    expect(recipeCmp.delta?.identical).toBe(true);
  });
});