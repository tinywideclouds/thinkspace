import { ChangeDetectionStrategy, Component, computed, input, output } from '@angular/core';
import {
  FileContextMetaData,
  FlowChallengePreset,
  FlowFanInPreset,
  FlowStagePlanConfig,
  PlannedFlowStageNode,
  PreviewContext,
} from '@org/llm-domain-chat';
import { ChallengeRetention } from '@org/llm-domain-thinkspace';
import {
  FileInspectablePanel,
  InspectorNodePanel,
  NodeInspectorFileRequest,
} from '../../node-inspector.models';

@Component({
  selector: 'llm-planned-node-panel',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './planned-node-panel.component.html',
})
export class PlannedNodePanelComponent
  implements InspectorNodePanel<PlannedFlowStageNode>, FileInspectablePanel
{
  public readonly item = input.required<PlannedFlowStageNode>();
  public readonly config = input.required<FlowStagePlanConfig>();
  public readonly workerPreview = input<PreviewContext | null>(null);
  public readonly editable = input<boolean>(false);
  public readonly supportsChallenge = input<boolean>(false);
  public readonly baseRef = input<string>('main');

  public readonly configChange = output<FlowStagePlanConfig>();
  public readonly requestFileInspect = output<NodeInspectorFileRequest>();

  public injectedFiles = computed<FileContextMetaData[]>(() => {
    const files = this.workerPreview()?.fileContexts ?? [];
    return files.filter((f) => f.level === 'injected');
  });

  public mapbookFiles = computed<FileContextMetaData[]>(() => {
    const files = this.workerPreview()?.fileContexts ?? [];
    return files.filter((f) => f.level === 'skeleton' || f.level === 'structural');
  });

  public retainedSet = computed<ReadonlySet<string>>(() => {
    return new Set(this.config().retainedFilePaths);
  });

  public retainedTokens = computed<number>(() => {
    const set = this.retainedSet();
    return this.injectedFiles().reduce(
      (sum, f) => (set.has(f.path) ? sum + (f.tokenCount || 0) : sum),
      0
    );
  });

  public effectiveBranchInstruction = computed<string>(() => {
    const st = this.item();
    if (st.agentId && this.config().branchInstructions[st.agentId] !== undefined) {
      return this.config().branchInstructions[st.agentId];
    }
    return st.instruction || '';
  });

  public onBranchInstructionInput(event: Event): void {
    const st = this.item();
    if (!this.editable() || !st.agentId) return;
    const value = (event.target as HTMLTextAreaElement).value;
    this.configChange.emit({
      ...this.config(),
      branchInstructions: {
        ...this.config().branchInstructions,
        [st.agentId]: value,
      },
    });
  }

  public isFileRetained(path: string): boolean {
    return this.retainedSet().has(path);
  }

  public toggleFile(path: string): void {
    if (!this.editable()) return;
    const next = new Set(this.config().retainedFilePaths);
    if (next.has(path)) {
      next.delete(path);
    } else {
      next.add(path);
    }
    this.configChange.emit({
      ...this.config(),
      retainedFilePaths: Array.from(next),
    });
  }

  public previewFile(path: string): void {
    const ref = this.baseRef() || 'main';
    this.requestFileInspect.emit({
      path,
      status: 'modified',
      ref,
      baseRef: ref,
    });
  }

  public setFanInPreset(preset: FlowFanInPreset): void {
    this.configChange.emit({
      ...this.config(),
      fanInPreset: preset,
    });
  }

  public setChallengePreset(preset: FlowChallengePreset): void {
    this.configChange.emit({
      ...this.config(),
      challengePreset: preset,
    });
  }

  public onRetentionChange(event: Event): void {
    const val = (event.target as HTMLSelectElement).value as ChallengeRetention | '';
    this.configChange.emit({
      ...this.config(),
      challengeRetention: val,
    });
  }

  public toggleAutoAccept(): void {
    this.configChange.emit({
      ...this.config(),
      autoAccept: !this.config().autoAccept,
    });
  }
}