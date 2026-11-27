import { create } from '@bufbuild/protobuf';
import {
  WSEvent,
  WSEventSchema,
  MessageType,
  FlowStatus,
  ContextStage as ProtoContextStage,
  DelegationStrategy as ProtoDelegationStrategy,
  GraphEvent as ProtoGraphEvent,
  FileChangeSummary as ProtoFileChangeSummary,
} from '@org/llm-core-protos';
import {
  AppEvent,
  CandidateReviewOption,
  ContextStage,
  DelegationStrategy,
  DigestMeta,
  FileChangeSummary,
  GraphEvent,
  TelemetryPayload,
} from './domain-models';
import { summarizeTraceOrInstruction } from './trace';

export class LlmFacade {
  private static mapFlowStatus(status: FlowStatus): 'UNSPECIFIED' | 'RUNNING' | 'COMPLETED' | 'FAILED' {
    switch (status) {
      case FlowStatus.RUNNING:
        return 'RUNNING';
      case FlowStatus.COMPLETED:
        return 'COMPLETED';
      case FlowStatus.FAILED:
        return 'FAILED';
      default:
        return 'UNSPECIFIED';
    }
  }

  private static mapContextStage(stage: ProtoContextStage): ContextStage {
    switch (stage) {
      case ProtoContextStage.MANAGER:
        return ContextStage.MANAGER;
      case ProtoContextStage.WORKER:
        return ContextStage.WORKER;
      default:
        return ContextStage.UNSPECIFIED;
    }
  }

  private static mapFileChangeSummaries(files: ProtoFileChangeSummary[] | undefined): FileChangeSummary[] {
    if (!files || files.length === 0) {
      return [];
    }
    return files.map((f) => ({
      path: f.path,
      oldPath: f.oldPath || undefined,
      status: f.status || 'modified',
      additions: f.additions ?? 0,
      deletions: f.deletions ?? 0,
    }));
  }

  private static formatCandidateResolutionContent(params: {
    accepted: boolean;
    passed: boolean;
    verificationStatus: string;
    resolutionStatus: string;
    filesCount: number;
    reason: string;
  }): string {
    const fileLabel = params.filesCount === 1 ? '1 file' : `${params.filesCount} files`;
    const isPendingOutcome =
      params.resolutionStatus === 'pending' ||
      (params.resolutionStatus === '' && params.verificationStatus !== '');

    if (isPendingOutcome) {
      if (params.verificationStatus === 'no_changes') {
        return 'Candidate completed (no file changes)';
      }
      const isVerified = params.verificationStatus === 'verified' || params.passed;
      if (isVerified) {
        return params.filesCount > 0
          ? `Candidate verified (${fileLabel} changed)`
          : 'Candidate verified';
      }
      const headline =
        params.filesCount > 0
          ? `Candidate verification failed (${fileLabel} changed)`
          : 'Candidate verification failed';
      const reasonSummary = summarizeTraceOrInstruction(params.reason);
      return reasonSummary ? `${headline}: ${reasonSummary}` : headline;
    }

    const statusLabel =
      params.resolutionStatus === 'superseded'
        ? 'SUPERSEDED'
        : params.accepted || params.resolutionStatus === 'accepted'
          ? 'ACCEPTED'
          : 'REJECTED';
    return params.reason ? `Proposal ${statusLabel}: ${params.reason}` : `Proposal ${statusLabel}`;
  }

  private static mapGraphEvent(protoEvent: ProtoGraphEvent): GraphEvent | null {
    if (!protoEvent.payload || protoEvent.payload.case === undefined) {
      console.warn(`[LlmFacade] GraphEvent ${protoEvent.id} has no valid payload.`);
      return null;
    }

    const base = {
      id: protoEvent.id,
      timestamp: Temporal.Instant.from(protoEvent.timestamp),
      tags: protoEvent.tags || [],
      tombstoned: protoEvent.tombstoned,
      metadata: protoEvent.metadata || {},
      edges: protoEvent.edges || {},
    };

    switch (protoEvent.payload.case) {
      case 'message': {
        const msgType = protoEvent.payload.value.type;
        let domainType: 'prompt' | 'model' | 'system' = 'prompt';

        if (msgType === MessageType.MODEL) {
          domainType = 'model';
        } else if (msgType === MessageType.SYSTEM) {
          domainType = 'system';
        }

        return {
          ...base,
          type: domainType,
          content: protoEvent.payload.value.text,
        };
      }

      case 'fileDelta':
        return {
          ...base,
          type: 'file_delta',
          content: protoEvent.payload.value.summary,
          path: protoEvent.payload.value.path,
          previewSnippet: protoEvent.payload.value.previewSnippet,
          fileRef: protoEvent.payload.value.fileRef,
          parentId: protoEvent.payload.value.parentId || undefined,
        };

      case 'candidateProposal':
        return {
          ...base,
          type: 'candidate_proposal',
          content: protoEvent.payload.value.description,
          candidateId: protoEvent.payload.value.candidateId,
          description: protoEvent.payload.value.description,
          files: protoEvent.payload.value.files || [],
          diffSnippet: protoEvent.payload.value.diffSnippet || '',
        };

      case 'candidateResolution': {
        const val = protoEvent.payload.value;
        const reason = val.reason || '';
        const verificationStatus = val.verificationStatus || '';
        const resolutionStatus =
          val.resolutionStatus ||
          (verificationStatus ? 'pending' : val.accepted ? 'accepted' : 'rejected');
        const files = this.mapFileChangeSummaries(val.files);
        const passed = val.passed || verificationStatus === 'verified';

        const summary = this.formatCandidateResolutionContent({
          accepted: val.accepted,
          passed,
          verificationStatus,
          resolutionStatus,
          filesCount: files.length,
          reason,
        });

        return {
          ...base,
          type: 'candidate_resolution',
          content: summary,
          candidateId: val.candidateId,
          accepted: val.accepted,
          reason,
          passed,
          verificationStatus,
          resolutionStatus,
          baseRef: val.baseRef || undefined,
          targetRef: val.targetRef || undefined,
          files,
        };
      }

      case 'flowExecution':
        return {
          ...base,
          type: 'flow_execution',
          content: protoEvent.payload.value.summary,
          flowId: protoEvent.payload.value.flowId,
          taskId: protoEvent.payload.value.taskId,
          task: protoEvent.payload.value.task,
          status: this.mapFlowStatus(protoEvent.payload.value.status),
          error: protoEvent.payload.value.error,
          agents: protoEvent.payload.value.agents.map((a) => ({
            agentId: a.agentId,
            candidateId: a.candidateId || undefined,
            passed: a.passed,
            instruction: a.instruction,
            rawPayload: a.rawPayload,
            verificationTrace: a.verificationTrace,
            stateDelta: a.stateDelta,
            baseRef: a.baseRef || undefined,
            targetRef: a.targetRef || undefined,
            files: this.mapFileChangeSummaries(a.files),
          })),
        };

      default:
        console.warn(`[LlmFacade] Unknown GraphEvent payload: ${protoEvent.payload}`);
        return null;
    }
  }

  static toDomain(protocolBufferEvent: WSEvent): AppEvent | null {
    if (!protocolBufferEvent.payload || protocolBufferEvent.payload.case === undefined) {
      return null;
    }

    switch (protocolBufferEvent.payload.case) {
      case 'chatStream':
        return {
          type: 'chat_stream',
          nodeId: protocolBufferEvent.payload.value.nodeId,
          text: protocolBufferEvent.payload.value.text,
        };

      case 'requestStrategy':
        return { type: 'request_strategy', active: protocolBufferEvent.payload.value.active };

      case 'requestReview': {
        const val = protocolBufferEvent.payload.value;
        const mappedCandidates: CandidateReviewOption[] = (val.candidates || []).map((c) => ({
          candidateId: c.candidateId,
          branchRef: c.branchRef || (c.candidateId ? `candidate/${c.candidateId}` : ''),
          agentId: c.agentId || '',
          passed: Boolean(c.passed),
          isSynthesis: Boolean(c.isSynthesis),
          verificationTrace: c.verificationTrace || '',
          files: this.mapFileChangeSummaries(c.files),
        }));

        const primaryBranch =
          val.branch || (mappedCandidates.length > 0 ? mappedCandidates[0].branchRef : '');

        const fallbackCandidates: CandidateReviewOption[] =
          mappedCandidates.length > 0
            ? mappedCandidates
            : primaryBranch
              ? [
                  {
                    candidateId: primaryBranch.replace(/^candidate\//, ''),
                    branchRef: primaryBranch,
                    agentId: primaryBranch.includes('synthesis') ? 'synthesis' : 'candidate',
                    passed: true,
                    isSynthesis: primaryBranch.includes('synthesis'),
                    verificationTrace: '',
                    files: [],
                  },
                ]
              : [];

        return {
          type: 'request_review',
          branch: primaryBranch,
          prompt: val.prompt || 'Select a candidate branch to merge into the timeline, or reject all.',
          candidates: fallbackCandidates,
        };
      }

      case 'requestTransition':
        return {
          type: 'request_transition',
          targetThinkState: protocolBufferEvent.payload.value.targetThinkState,
          reasoning: protocolBufferEvent.payload.value.reasoning,
        };

      case 'availableSpaces':
        return {
          type: 'available_spaces',
          spaces: protocolBufferEvent.payload.value.spaces.map((space) => ({
            id: space.id,
            name: space.name,
            isConfigured: space.isConfigured,
          })),
        };

      case 'syncHistory': {
        const validEvents = protocolBufferEvent.payload.value.recentEvents
          .map((e) => this.mapGraphEvent(e))
          .filter((e): e is GraphEvent => e !== null);

        return {
          type: 'sync_history',
          recentEvents: validEvents,
          digests: Object.entries(protocolBufferEvent.payload.value.digests).reduce(
            (accumulator, [key, digest]) => {
              accumulator[key] = {
                id: digest.id,
                summary: digest.summary,
                isSticky: digest.isSticky,
              };
              return accumulator;
            },
            {} as Record<string, DigestMeta>
          ),
          focus: {
            primaryFocus: protocolBufferEvent.payload.value.focus?.primaryFocus || [],
            relatedContext: protocolBufferEvent.payload.value.focus?.relatedContext || [],
            dormantLenses: protocolBufferEvent.payload.value.focus?.dormantLenses || [],
          },
          nextCursor: protocolBufferEvent.payload.value.nextCursor,
          hasMore: protocolBufferEvent.payload.value.hasMore,
          coordinate: {
            spaceId: protocolBufferEvent.payload.value.spaceId,
            chatId: protocolBufferEvent.payload.value.chatId,
            projectionId: protocolBufferEvent.payload.value.projectionId,
          },
        };
      }

      case 'syncSubGraph': {
        const validEvents = protocolBufferEvent.payload.value.events
          .map((e) => this.mapGraphEvent(e))
          .filter((e): e is GraphEvent => e !== null);

        return {
          type: 'sync_subgraph',
          events: validEvents,
          coordinate: {
            spaceId: protocolBufferEvent.payload.value.spaceId,
            chatId: protocolBufferEvent.payload.value.chatId,
            projectionId: protocolBufferEvent.payload.value.projectionId,
          },
        };
      }

      case 'previewContext':
        return {
          type: 'preview_context',
          context: {
            spaceId: protocolBufferEvent.payload.value.spaceId || '',
            chatId: protocolBufferEvent.payload.value.chatId || '',
            previewId: protocolBufferEvent.payload.value.previewId || '',
            stage: this.mapContextStage(protocolBufferEvent.payload.value.stage),
            managerSystemPrompt: protocolBufferEvent.payload.value.managerSystemPrompt || '',
            longTermMemory: protocolBufferEvent.payload.value.longTermMemory || [],
            recentHistory: protocolBufferEvent.payload.value.recentHistory || [],
            fileContexts: (protocolBufferEvent.payload.value.fileContexts || []).map((context) => ({
              path: context.path,
              level: context.level,
              tokenCount: context.tokenCount,
            })),
            focus: {
              primaryFocus: protocolBufferEvent.payload.value.focus?.primaryFocus || [],
              relatedContext: protocolBufferEvent.payload.value.focus?.relatedContext || [],
              dormantLenses: protocolBufferEvent.payload.value.focus?.dormantLenses || [],
            },
          },
        };

      case 'telemetryEvent': {
        const telemetry = protocolBufferEvent.payload.value;

        let domainPayload: TelemetryPayload | undefined = undefined;
        if (telemetry.event?.payload) {
          switch (telemetry.event.payload.case) {
            case 'flowPayload':
              domainPayload = {
                type: 'flow',
                flowId: telemetry.event.payload.value.flowId,
                taskId: telemetry.event.payload.value.taskId,
                agentCount: telemetry.event.payload.value.agentCount,
              };
              break;
            case 'agentPayload':
              domainPayload = {
                type: 'agent',
                flowId: telemetry.event.payload.value.flowId,
                agentId: telemetry.event.payload.value.agentId,
                agentIndex: telemetry.event.payload.value.agentIndex,
                instruction: telemetry.event.payload.value.instruction,
                attempt: telemetry.event.payload.value.attempt,
                trace: telemetry.event.payload.value.trace,
                candidateId: telemetry.event.payload.value.candidateId,
                passed: telemetry.event.payload.value.passed,
              };
              break;
            case 'transitionPayload':
              domainPayload = {
                type: 'transition',
                targetThinkState: telemetry.event.payload.value.targetThinkState,
              };
              break;
          }
        }

        return {
          type: 'telemetry_event',
          channel: telemetry.channel,
          id: telemetry.event?.id || '',
          eventType: telemetry.event?.type || '',
          timestamp: telemetry.event?.timestamp
            ? Temporal.Instant.from(telemetry.event.timestamp)
            : Temporal.Now.instant(),
          message: telemetry.event?.message || '',
          summary: telemetry.event?.summary || '',
          payload: domainPayload,
        };
      }

      case 'streamedGraphEvent': {
        const protoGraphEvent = protocolBufferEvent.payload.value.event;
        if (!protoGraphEvent) return null;

        const mappedDomainEvent = this.mapGraphEvent(protoGraphEvent);
        if (!mappedDomainEvent) return null;

        return {
          type: 'streamed_graph_event',
          event: mappedDomainEvent,
          coordinate: {
            spaceId: protocolBufferEvent.payload.value.spaceId,
            chatId: protocolBufferEvent.payload.value.chatId,
            projectionId: protocolBufferEvent.payload.value.projectionId,
          },
        };
      }

      default:
        console.warn(
          `[LlmFacade] Unhandled inbound protocol buffer case: ${protocolBufferEvent.payload.case}`
        );
        return null;
    }
  }

  static createSubmitPrompt(text: string, spaceId: string, chatId: string): WSEvent {
    return create(WSEventSchema, {
      payload: { case: 'submitPrompt', value: { text, spaceId, chatId } },
    });
  }

  static createLoadHistory(spaceId: string, chatId: string, cursor: string, limit: number): WSEvent {
    return create(WSEventSchema, {
      payload: { case: 'loadHistory', value: { spaceId, chatId, cursor, limit } },
    });
  }

  static createApproveContext(
    approved: boolean,
    retainedFilePaths: string[] = [],
    retainedHistoryIndices: number[] = []
  ): WSEvent {
    return create(WSEventSchema, {
      payload: {
        case: 'approveContext',
        value: { approved, retainedFilePaths, retainedHistoryIndices },
      },
    });
  }

  static createSelectStrategy(strategy: DelegationStrategy, autoAccept = false): WSEvent {
    return create(WSEventSchema, {
      payload: {
        case: 'selectStrategy',
        value: {
          strategyId: strategy as unknown as ProtoDelegationStrategy,
          autoAccept,
        },
      },
    });
  }

  static createReviewDecision(branch: string, accepted: boolean, reason = ''): WSEvent {
    return create(WSEventSchema, {
      payload: {
        case: 'reviewDecision',
        value: {
          branch,
          accepted,
          reason,
        },
      },
    });
  }

  static createLoadSubGraph(spaceId: string, chatId: string, graphId: string): WSEvent {
    return create(WSEventSchema, {
      payload: { case: 'loadSubGraph', value: { spaceId, chatId, graphId } },
    });
  }

  static createTransitionDecision(approved: boolean): WSEvent {
    return create(WSEventSchema, {
      payload: { case: 'transitionDecision', value: { approved } },
    });
  }

  static createForkChat(spaceId: string, chatId: string, targetEventId: string): WSEvent {
    return create(WSEventSchema, {
      payload: { case: 'forkChat', value: { spaceId, chatId, targetEventId } },
    });
  }

  static createInlineEdit(
    spaceId: string,
    chatId: string,
    targetEventId: string,
    newText: string
  ): WSEvent {
    return create(WSEventSchema, {
      payload: { case: 'inlineEdit', value: { spaceId, chatId, targetEventId, newText } },
    });
  }

  static createSwitchBranch(spaceId: string, chatId: string, targetBranch: string): WSEvent {
    return create(WSEventSchema, {
      payload: { case: 'switchBranch', value: { spaceId, chatId, targetBranch } },
    });
  }
}