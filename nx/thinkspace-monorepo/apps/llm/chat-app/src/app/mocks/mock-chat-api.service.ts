import { Injectable } from '@angular/core';
import {
  ChatItem,
  ContextRecipeComparison,
  ContextRecipeMeta,
  DigestKind,
  DigestMeta,
  RecipeInspectionMode,
} from '@org/llm-domain-chat';

@Injectable({ providedIn: 'root' })
export class MockChatApiService {
  public async getEventsByIds(
    _spaceId: string,
    _chatId: string,
    _eventIds: string[]
  ): Promise<ChatItem[]> {
    return [];
  }

  public async getEventsWindow(
    _spaceId: string,
    _chatId: string,
    _beforeId: string,
    _limit: number,
    _afterId?: string
  ): Promise<ChatItem[]> {
    return [];
  }

  public async getDigests(
    _spaceId: string,
    _chatId: string,
    _beforeId: string,
    _limit: number,
    _kind?: DigestKind
  ): Promise<DigestMeta[]> {
    return [];
  }

  public async patchDigest(
    _spaceId: string,
    _chatId: string,
    digestId: string,
    patch: { isSticky?: boolean; title?: string }
  ): Promise<DigestMeta> {
    return {
      id: digestId,
      kind: 'main',
      ...(patch.title !== undefined ? { title: patch.title } : {}),
      summary: '',
      isSticky: Boolean(patch.isSticky),
      tags: [],
      summarizedEvents: [],
    };
  }

  public async tombstoneEvent(
    _spaceId: string,
    _chatId: string,
    _eventId: string
  ): Promise<void> {
    return;
  }

  public async detachEvent(
    _spaceId: string,
    _chatId: string,
    _eventId: string,
    _reason?: string
  ): Promise<void> {
    return;
  }

  public async pinEvent(
    _spaceId: string,
    _chatId: string,
    _eventId: string,
    _options: { pinUi?: boolean; pinContext?: boolean }
  ): Promise<void> {
    return;
  }

  public async getContextPreviewMarkdown(
    spaceId: string,
    chatId: string,
    previewId: string
  ): Promise<string> {
    return `# Mock Context Preview (${previewId})\n\nSpace: ${spaceId} · Chat: ${chatId}`;
  }

  public async listNodeRecipes(
    _spaceId: string,
    _chatId: string,
    _nodeId: string
  ): Promise<ContextRecipeMeta[]> {
    return [];
  }

  public async inspectContextRecipe(
    _spaceId: string,
    _chatId: string,
    recipeId: string,
    mode: RecipeInspectionMode = 'compare'
  ): Promise<ContextRecipeComparison> {
    await new Promise((resolve) => setTimeout(resolve, 60));

    return {
      mode,
      recipe: {
        id: recipeId,
        targetNodeId: 'mock-node',
        subGraphName: 'main',
        role: recipeId.includes('worker')
          ? 'worker'
          : recipeId.includes('challenger')
            ? 'challenger'
            : recipeId.includes('synthesis')
              ? 'synthesis'
              : 'manager',
        model: 'gemini-4-carbon',
        thinking: 'high',
        contextStrategy: 'long',
        thinkState: 'golang',
        configScope: 'space',
        iteration: 0,
        createdAt: '2026-10-23T12:00:00Z',
        workbenchHeads: { workbench: 'a1b2c3d' },
        primaryFocus: ['backend', 'golang'],
        relatedContext: [],
        dormantLenses: ['auth'],
        droppedNodeIds: [],
        droppedFilePaths: [],
        tokenSummary: {
          rulesTokens: 180,
          mapbookTokens: 45,
          stableMemoryTokens: 25,
          recalledTokens: 35,
          longTermTokens: 60,
          workingMemTokens: 90,
          catalystTokens: 25,
          workbenchTokens: 110,
          totalTokens: 510,
          promptTokens: 5200,
          cachedTokens: 4320,
          thoughtsTokens: 195,
          outputTokens: 110,
        },
      },
      asSent: {
        persona: 'You are operating within an automated Go ThinkSpace.',
        formattingConstraints: '',
        mapbookLayers: [
          { layer: 'Structural', content: 'Directory Tree:\n- src/\n  - src/main.go' },
        ],
        longTermMemory: ['Pinned architecture invariant: standard net/http'],
        stableMemory: ['Pinned architecture invariant: standard net/http'],
        recalledMemory: ['[CONTEXT HORIZON METADATA]\nActive Topic Focus: backend, golang'],
        workingMemory: [{ role: 'user', content: 'Scaffold initial HTTP server' }],
        catalyst: { role: 'user', content: 'Extract pure projection layer' },
        workbench: [
          { path: 'src/main.go', content: 'package main\nfunc main() {}\n', tokenCount: 8 },
        ],
        activeTags: ['backend'],
        contextStrategy: 'long',
      },
      asNow: {
        persona: 'You are operating within an automated Go ThinkSpace.',
        formattingConstraints: '',
        mapbookLayers: [
          {
            layer: 'Structural',
            content: 'Directory Tree:\n- src/\n  - src/main.go\n  - src/projection.go',
          },
        ],
        longTermMemory: [
          'Pinned architecture invariant: standard net/http',
          'Recent digest: Projection layer extracted into src/projection.go',
        ],
        stableMemory: ['Pinned architecture invariant: standard net/http'],
        recalledMemory: [
          'Recent digest: Projection layer extracted into src/projection.go',
        ],
        workingMemory: [{ role: 'user', content: 'Scaffold initial HTTP server' }],
        catalyst: { role: 'user', content: 'Extract pure projection layer' },
        workbench: [
          {
            path: 'src/main.go',
            content:
              'package main\nfunc main() { startServerWithEngine(NewProjectionEngine()) }\n',
            tokenCount: 18,
          },
        ],
        activeTags: ['backend'],
        contextStrategy: 'long',
      },
      currentConfigScope: 'space',
      delta: {
        identical: false,
        configChanged: false,
        oldConfigScope: 'space',
        newConfigScope: 'space',
        personaChanged: false,
        formattingChanged: false,
        changedMapbookLayers: ['Structural'],
        addedLongTermCount: 1,
        removedLongTermCount: 0,
        workingMemoryOldCount: 1,
        workingMemoryNewCount: 1,
        workingMemoryChanged: false,
        catalystChanged: false,
        fileDeltas: [{ path: 'src/main.go', status: 'modified', oldTokens: 8, newTokens: 18 }],
        tokenDelta: 42,
      },
    };
  }
}