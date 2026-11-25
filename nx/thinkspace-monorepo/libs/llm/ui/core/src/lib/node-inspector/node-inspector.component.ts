import { Component, computed, effect, input, output, signal } from '@angular/core';
import { CommonModule } from '@angular/common';
import {
  FileChangeRecord,
  blocksToNewLineRanges,
  blocksToOldLineRanges,
  createFileChangeRecord,
  diffTextToChangeBlocks,
  reconstructOldLines,
} from '@org/core-file-utils';
import { AgentRecord, summarizeTraceOrInstruction } from '@org/llm-core-facade';
import { ChatItem, FlowExecutionChatItem } from '@org/llm-state-chat';

export interface NodeInspectorFileRequest {
  path: string;
  ref: string;
}

function extractDiffPaths(diffText: string): string[] {
  if (!diffText) return [];
  const paths = new Set<string>();
  const regex = /^(?:\+\+\+ b\/|--- a\/|diff --git a\/.+? b\/)(.+)$/gm;
  let match: RegExpExecArray | null = regex.exec(diffText);
  while (match) {
    const candidatePath = match[1].trim();
    if (candidatePath && candidatePath !== '/dev/null') {
      paths.add(candidatePath);
    }
    match = regex.exec(diffText);
  }
  return Array.from(paths);
}

function isConnectedToFlow(item: ChatItem, flowNode: FlowExecutionChatItem, flowNodeIds: Set<string>): boolean {
  if (item.id === flowNode.id) return true;
  if (item.type === 'flow_execution' && item.flowId === flowNode.flowId) return true;
  if (item.metadata?.['flow_id'] && flowNode.flowId && item.metadata['flow_id'] === flowNode.flowId) {
    return true;
  }
  if (item.type === 'file_delta' && item.parentId && flowNodeIds.has(item.parentId)) {
    return true;
  }

  const flowCandidateIds = new Set(
    flowNode.agents.map((a) => a.candidateId).filter((id): id is string => Boolean(id))
  );
  if ('candidateId' in item && item.candidateId && flowCandidateIds.has(item.candidateId)) {
    return true;
  }

  const edgeValues = Object.values(item.edges || {});
  if (edgeValues.some((targetId) => flowNodeIds.has(targetId))) {
    return true;
  }

  const flowEdgeValues = Object.values(flowNode.edges || {});
  if (flowEdgeValues.includes(item.id)) {
    return true;
  }

  return false;
}

@Component({
  selector: 'llm-node-inspector',
  standalone: true,
  imports: [CommonModule],
  templateUrl: './node-inspector.component.html',
  styleUrl: './node-inspector.component.scss',
  host: { class: 'block' },
})
export class NodeInspectorComponent {
  public node = input<ChatItem | null>(null);
  public contextItems = input<ChatItem[]>([]);
  public inspectorClosed = output<void>();
  public requestFileInspect = output<NodeInspectorFileRequest>();

  public selectedAgentId = signal<string | null>(null);
  public splitView = signal<boolean>(false);

  constructor() {
    effect(() => {
      const current = this.node();
      if (!current || current.type !== 'flow_execution') {
        this.selectedAgentId.set(null);
        return;
      }
      if (current.agents.length > 0 && !current.agents.some((a) => a.agentId === this.selectedAgentId())) {
        this.selectedAgentId.set(current.agents[0].agentId);
      }
    });
  }

  public nodeTitle = computed<string>(() => {
    const current = this.node();
    if (!current) return '';
    if (current.type === 'flow_execution') return current.task || current.flowId || 'Flow Execution';
    if (current.type === 'file_delta') return current.path || 'File Update';
    if (current.type === 'candidate_resolution') return `Candidate ${current.candidateId}`;
    if (current.type === 'candidate_proposal') return `Proposal ${current.candidateId}`;
    return current.type;
  });

  public flowAgents = computed<AgentRecord[]>(() => {
    const current = this.node();
    return current?.type === 'flow_execution' ? current.agents : [];
  });

  public activeAgent = computed<AgentRecord | null>(() => {
    const agents = this.flowAgents();
    if (agents.length === 0) return null;
    const selectedId = this.selectedAgentId();
    return agents.find((a) => a.agentId === selectedId) ?? agents[0];
  });

  public traceSummary = computed<string | undefined>(() => {
    const agent = this.activeAgent();
    if (!agent) return undefined;
    return summarizeTraceOrInstruction(agent.verificationTrace, agent.instruction);
  });

  public fileChanges = computed<FileChangeRecord[]>(() => {
    const current = this.node();
    if (!current) return [];

    const allContext = this.contextItems();
    const acceptedByCandidate = new Map<string, boolean>();
    for (const item of allContext) {
      if (item.type === 'candidate_resolution' && item.candidateId) {
        acceptedByCandidate.set(item.candidateId, item.accepted);
      }
    }

    if (current.type === 'file_delta') {
      const blocks = current.previewSnippet ? diffTextToChangeBlocks(current.previewSnippet) : [];
      const filePath = current.path || extractDiffPaths(current.previewSnippet || '')[0] || `node/${current.id}`;
      return [
        createFileChangeRecord({
          path: filePath,
          blocks,
          traceSummary: summarizeTraceOrInstruction(current.content),
        }),
      ];
    }

    if (current.type === 'flow_execution') {
      const records: FileChangeRecord[] = [];
      const seenKeys = new Set<string>();

      const pushUnique = (record: FileChangeRecord) => {
        const key = `${record.path}::${record.candidateId ?? ''}::${record.agentId ?? ''}`;
        if (!seenKeys.has(key)) {
          seenKeys.add(key);
          records.push(record);
        }
      };

      const targetAgents = this.activeAgent() ? [this.activeAgent()!] : current.agents;
      for (const agent of targetAgents) {
        if (!agent.stateDelta) continue;
        const parsedPaths = extractDiffPaths(agent.stateDelta);
        const blocks = diffTextToChangeBlocks(agent.stateDelta);
        const accepted = agent.candidateId ? acceptedByCandidate.get(agent.candidateId) : undefined;
        const summary = summarizeTraceOrInstruction(agent.verificationTrace, agent.instruction);

        if (parsedPaths.length > 0) {
          for (const filePath of parsedPaths) {
            pushUnique(
              createFileChangeRecord({
                path: filePath,
                blocks,
                candidateId: agent.candidateId || undefined,
                agentId: agent.agentId,
                passed: agent.passed,
                accepted,
                traceSummary: summary,
              })
            );
          }
        } else {
          pushUnique(
            createFileChangeRecord({
              path: agent.candidateId ? `candidate/${agent.candidateId}` : `${agent.agentId}/delta`,
              blocks,
              candidateId: agent.candidateId || undefined,
              agentId: agent.agentId,
              passed: agent.passed,
              accepted,
              traceSummary: summary,
            })
          );
        }
      }

      const flowNodeIds = new Set<string>([current.id]);
      for (const item of allContext) {
        const edges = item.edges || {};
        if (Object.values(edges).includes(current.id)) {
          flowNodeIds.add(item.id);
        }
      }

      const connectedItems = allContext.filter((item) => isConnectedToFlow(item, current, flowNodeIds));

      for (const item of connectedItems) {
        if (item.type === 'file_delta') {
          const blocks = item.previewSnippet ? diffTextToChangeBlocks(item.previewSnippet) : [];
          const filePath = item.path || extractDiffPaths(item.previewSnippet || '')[0];
          if (filePath) {
            pushUnique(
              createFileChangeRecord({
                path: filePath,
                blocks,
                agentId: item.metadata?.['agent_id'] || undefined,
                traceSummary: summarizeTraceOrInstruction(item.content),
              })
            );
          }
        } else if (item.type === 'candidate_proposal') {
          const blocks = item.diffSnippet ? diffTextToChangeBlocks(item.diffSnippet) : [];
          const paths =
            item.files && item.files.length > 0
              ? item.files
              : extractDiffPaths(item.diffSnippet || '');
          const accepted = item.candidateId ? acceptedByCandidate.get(item.candidateId) : undefined;
          const summary = summarizeTraceOrInstruction(item.description || item.content);

          for (const filePath of paths) {
            pushUnique(
              createFileChangeRecord({
                path: filePath,
                blocks,
                candidateId: item.candidateId,
                accepted,
                traceSummary: summary,
              })
            );
          }
        }
      }

      return records;
    }

    if (current.type === 'candidate_proposal') {
      const blocks = current.diffSnippet ? diffTextToChangeBlocks(current.diffSnippet) : [];
      const paths =
        current.files && current.files.length > 0
          ? current.files
          : extractDiffPaths(current.diffSnippet || '');
      const accepted = current.candidateId ? acceptedByCandidate.get(current.candidateId) : undefined;
      return paths.map((filePath) =>
        createFileChangeRecord({
          path: filePath,
          blocks,
          candidateId: current.candidateId,
          accepted,
          traceSummary: summarizeTraceOrInstruction(current.description || current.content),
        })
      );
    }

    if (current.type === 'candidate_resolution') {
      const records: FileChangeRecord[] = [];
      for (const item of allContext) {
        if (item.type === 'flow_execution') {
          for (const agent of item.agents) {
            if (agent.candidateId === current.candidateId && agent.stateDelta) {
              const paths = extractDiffPaths(agent.stateDelta);
              const blocks = diffTextToChangeBlocks(agent.stateDelta);
              for (const filePath of paths.length > 0 ? paths : [`${agent.agentId}/delta`]) {
                records.push(
                  createFileChangeRecord({
                    path: filePath,
                    blocks,
                    candidateId: agent.candidateId,
                    agentId: agent.agentId,
                    passed: agent.passed,
                    accepted: current.accepted,
                    traceSummary: summarizeTraceOrInstruction(agent.verificationTrace, agent.instruction),
                  })
                );
              }
            }
          }
        } else if (item.type === 'candidate_proposal' && item.candidateId === current.candidateId) {
          const blocks = item.diffSnippet ? diffTextToChangeBlocks(item.diffSnippet) : [];
          const paths =
            item.files && item.files.length > 0
              ? item.files
              : extractDiffPaths(item.diffSnippet || '');
          for (const filePath of paths) {
            records.push(
              createFileChangeRecord({
                path: filePath,
                blocks,
                candidateId: current.candidateId,
                accepted: current.accepted,
                traceSummary: summarizeTraceOrInstruction(item.description || item.content),
              })
            );
          }
        }
      }
      return records;
    }

    return [];
  });

  public resolveRefForChange(change: FileChangeRecord): string {
    const current = this.node();
    if (current?.type === 'file_delta' && current.fileRef) {
      return current.fileRef;
    }
    if (change.candidateId) {
      return change.accepted === false ? `proposal-${change.candidateId}` : `candidate/${change.candidateId}`;
    }
    return '';
  }

  public getNewRanges(change: FileChangeRecord) {
    return blocksToNewLineRanges(change.blocks, {
      candidateId: change.candidateId,
      agentId: change.agentId,
      accepted: change.accepted,
    });
  }

  public getOldRanges(change: FileChangeRecord) {
    return blocksToOldLineRanges(change.blocks, {
      candidateId: change.candidateId,
      agentId: change.agentId,
      accepted: change.accepted,
    });
  }

  public getReconstructedOldLines(change: FileChangeRecord, newContent: string): string[] {
    return reconstructOldLines(newContent, change.blocks);
  }
}