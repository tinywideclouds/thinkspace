import { ChangeDetectionStrategy, Component, computed, input, output } from '@angular/core';
import {
  ChatItem,
  FileContextMetaData,
  FlowChallengePreset,
  FlowExecutionChatItem,
  FlowFanInPreset,
  FlowStagePlanConfig,
  PreviewContext,
} from '@org/llm-domain-chat';
import { ChallengeRetention } from '@org/llm-domain-thinkspace';
import {
  CollapsibleScopePanel,
  FileInspectablePanel,
  NodeInspectorFileRequest,
} from '@org/llm-ui-node-inspector';
import { FlowBranchSummary, FlowLiveStageSnapshot } from '../flow-graph.models';

@Component({
  selector: 'llm-flow-overview-panel',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './flow-overview-panel.component.html',
  host: {
    class: 'block w-full',
  },
})
export class FlowOverviewPanelComponent
  implements CollapsibleScopePanel, FileInspectablePanel
{
  public readonly flowId = input.required<string>();
  public readonly flowItem = input<FlowExecutionChatItem | null>(null);
  public readonly rootNode = input<ChatItem | null>(null);
  public readonly branches = input<FlowBranchSummary[]>([]);
  public readonly config = input.required<FlowStagePlanConfig>();
  public readonly workerPreview = input<PreviewContext | null>(null);
  public readonly editable = input<boolean>(false);
  public readonly awaitingResolution = input<'strategy' | 'review' | null>(null);
  public readonly supportsChallenge = input<boolean>(false);
  public readonly baseRef = input<string>('main');
  public readonly collapsed = input<boolean>(false);
  public readonly liveStage = input<FlowLiveStageSnapshot | null>(null);

  public readonly collapseToggled = output<void>();
  public readonly branchSelected = output<string>();
  public readonly rootNodeSelected = output<ChatItem>();
  public readonly configChange = output<FlowStagePlanConfig>();
  public readonly requestFileInspect = output<NodeInspectorFileRequest>();

  public isSingleBranch = computed<boolean>(() => this.branches().length <= 1);

  public isTerminal = computed<boolean>(() => {
    if (this.awaitingResolution() !== null) {
      return false;
    }
    const st = this.flowItem()?.status;
    return st === 'COMPLETED' || st === 'FAILED';
  });

  public activeHeadline = computed<string | null>(() => {
    const ls = this.liveStage();
    if (!ls?.isRunning || this.editable() || this.awaitingResolution() !== null) {
      return null;
    }
    return ls.stageHeadline?.trim() || null;
  });

  public displaySummary = computed<string>(() => {
    const raw = (this.flowItem()?.content || '').trim();
    const pending = this.awaitingResolution();
    if (pending && (!raw || raw === 'Flow completed.')) {
      return pending === 'review'
        ? 'Candidate verified — awaiting review decision above.'
        : 'Worker execution finished — select next step above.';
    }
    return raw;
  });

  public statusBadge = computed<{ label: string; classes: string }>(() => {
    if (this.editable()) {
      return {
        label: 'BLUEPRINT',
        classes: 'bg-indigo-100 text-indigo-800 border-indigo-200',
      };
    }
    const pending = this.awaitingResolution();
    if (pending === 'review') {
      return {
        label: 'AWAITING REVIEW',
        classes: 'bg-amber-100 text-amber-900 border-amber-300',
      };
    }
    if (pending === 'strategy') {
      return {
        label: 'AWAITING STRATEGY',
        classes: 'bg-amber-100 text-amber-900 border-amber-300',
      };
    }
    const status = this.flowItem()?.status;
    if (status === 'COMPLETED') {
      return {
        label: 'COMPLETED',
        classes: 'bg-emerald-100 text-emerald-800 border-emerald-200',
      };
    }
    if (status === 'FAILED') {
      return {
        label: 'FAILED',
        classes: 'bg-red-100 text-red-800 border-red-200',
      };
    }
    return {
      label: 'RUNNING',
      classes: 'bg-sky-100 text-sky-900 border-sky-300',
    };
  });

  public rootHasRecipe = computed<boolean>(() => {
    return Boolean(this.rootNode()?.metadata?.['context_recipe_id']?.trim());
  });

  public injectedFiles = computed<FileContextMetaData[]>(() => {
    const files = this.workerPreview()?.fileContexts ?? [];
    return files.filter((f) => f.level === 'injected');
  });

  public retainedSet = computed<ReadonlySet<string>>(
    () => new Set(this.config().retainedFilePaths)
  );

  public retainedTokens = computed<number>(() => {
    const set = this.retainedSet();
    return this.injectedFiles().reduce(
      (sum, f) => (set.has(f.path) ? sum + (f.tokenCount || 0) : sum),
      0
    );
  });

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
    if (this.isTerminal()) return;
    this.configChange.emit({
      ...this.config(),
      fanInPreset: preset,
    });
  }

  public setChallengePreset(preset: FlowChallengePreset): void {
    if (this.isTerminal()) return;
    this.configChange.emit({
      ...this.config(),
      challengePreset: preset,
    });
  }

  public onRetentionChange(event: Event): void {
    if (this.isTerminal()) return;
    const val = (event.target as HTMLSelectElement).value as ChallengeRetention | '';
    this.configChange.emit({
      ...this.config(),
      challengeRetention: val,
    });
  }

  public toggleAutoAccept(): void {
    if (this.isTerminal()) return;
    this.configChange.emit({
      ...this.config(),
      autoAccept: !this.config().autoAccept,
    });
  }

  public getBranchBadgeClass(status: FlowBranchSummary['status']): string {
    switch (status) {
      case 'merged':
        return 'bg-emerald-100 text-emerald-900 border-emerald-300';
      case 'verified':
        return 'bg-emerald-50 text-emerald-800 border-emerald-200';
      case 'failed':
        return 'bg-amber-50 text-amber-900 border-amber-200';
      case 'running':
        return 'bg-sky-100 text-sky-900 border-sky-300';
      default:
        return 'bg-indigo-50 text-indigo-700 border-indigo-200';
    }
  }
}