import { Injectable, computed, inject } from '@angular/core';
import { DigestMeta } from '@org/llm-core-facade';
import {
  CognitiveStore,
  FlowExecutionChatItem,
  FlowStore,
  TimelineStore,
} from '@org/llm-state-chat';

@Injectable({ providedIn: 'root' })
export class CognitiveGraphFacade {
  private cognitive = inject(CognitiveStore);
  private timeline = inject(TimelineStore);
  private flow = inject(FlowStore);

  public digests = this.cognitive.activeDigests;
  public activeFeed = this.timeline.coreChat;
  public flowStates = this.flow.flowStates;
  public focus = this.cognitive.activeFocus;

  public stickyNodes = computed<DigestMeta[]>(() =>
    Object.values(this.digests()).filter((d) => d.isSticky)
  );

  public trajectoryNodes = computed<DigestMeta[]>(() =>
    Object.values(this.digests()).filter((d) => !d.isSticky)
  );

  public inspectFlow(item: FlowExecutionChatItem): void {
    this.flow.inspectFlow(item);
  }

  public viewGraph(flowId: string): void {
    this.flow.inspectedParentGraphId?.set(null);
    this.flow.inspectedGraphId.set(flowId);
  }

  public isDigestInFocus(node: DigestMeta): boolean {
    const focusData = this.focus();
    if (!focusData) return false;

    const activeTags = new Set([
      ...(focusData.primaryFocus || []),
      ...(focusData.relatedContext || []),
    ]);
    if (activeTags.size === 0) return false;

    if ((node.tags ?? []).some((t) => activeTags.has(t))) {
      return true;
    }
    return Array.from(activeTags).some((tag) => node.summary.includes(`#${tag}`));
  }

  public isNodeInFocus(summary: string): boolean {
    return this.isDigestInFocus({
      id: '',
      summary,
      isSticky: false,
      tags: [],
      summarizedEvents: [],
    });
  }
}