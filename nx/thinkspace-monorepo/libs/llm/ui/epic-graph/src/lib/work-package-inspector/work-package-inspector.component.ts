import {
  ChangeDetectionStrategy,
  Component,
  computed,
  input,
  linkedSignal,
  output,
  signal,
} from '@angular/core';
import { FanInMode, WorkPackage } from '@org/llm-core-facade';
import {
  CollapsibleScopePanel,
  FileInspectablePanel,
  InspectorNodePanel,
  NodeInspectorFileRequest,
} from '@org/llm-ui-node-inspector';
import { EpicFileChangeView } from '../epic-graph.models';
import { cloneWorkPackage } from '../epic-plan.helpers';

export type InspectorSectionKey =
  | 'title'
  | 'agents'
  | 'fanin'
  | 'instruction'
  | 'files'
  | 'deps'
  | 'changes';

function parseTargetFileLines(raw: string): string[] {
  return Array.from(
    new Set(
      raw
        .split(/\r?\n/)
        .map((line) => line.trim())
        .filter(Boolean)
    )
  );
}

@Component({
  selector: 'llm-work-package-inspector',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './work-package-inspector.component.html',
  host: {
    class: 'block w-full',
  },
})
export class WorkPackageInspectorComponent
  implements
    InspectorNodePanel<WorkPackage>,
    CollapsibleScopePanel,
    FileInspectablePanel
{
  public readonly item = input.required<WorkPackage>();
  public readonly allPackages = input<WorkPackage[]>([]);
  public readonly editable = input<boolean>(false);
  public readonly collapsed = input<boolean>(false);
  public readonly defaultFanInMode = input<FanInMode>('timeline_review');
  public readonly candidateChanges = input<EpicFileChangeView[]>([]);
  public readonly activeFilePath = input<string | null>(null);
  public readonly canOpenExecutionTrace = input<boolean>(false);

  public readonly packageUpdated = output<WorkPackage>();
  public readonly requestFileInspect = output<NodeInspectorFileRequest>();
  public readonly openExecutionTrace = output<string>();
  public readonly openSubGraph = output<WorkPackage>();
  public readonly collapseToggled = output<void>();
  public readonly closed = output<void>();

  public collapsedSections = signal<Set<InspectorSectionKey>>(new Set());

  /**
   * Preserves in-progress newlines while editing targetFiles in the textarea,
   * re-syncing only when switching packages or when external resets alter the parsed file set.
   */
  public targetFilesDraft = linkedSignal<
    WorkPackage,
    { id: string; text: string }
  >({
    source: this.item,
    computation: (pkg, previous) => {
      const incomingFiles = pkg.targetFiles ?? [];
      if (previous?.value && previous.value.id === pkg.id) {
        const draftFiles = parseTargetFileLines(previous.value.text);
        if (
          draftFiles.length === incomingFiles.length &&
          draftFiles.every((f, idx) => f === incomingFiles[idx])
        ) {
          return previous.value;
        }
      }
      return {
        id: pkg.id,
        text: incomingFiles.join('\n'),
      };
    },
  });

  public targetFilesText = computed<string>(() => this.targetFilesDraft().text);

  public availableDependencies = computed<WorkPackage[]>(() => {
    const currentId = this.item().id;
    return this.allPackages().filter((pkg) => pkg.id !== currentId);
  });

  public effectiveFanInMode = computed<FanInMode>(() => {
    return this.item().fanInMode ?? this.defaultFanInMode();
  });

  public hasSubGraph = computed<boolean>(() => {
    return Boolean(this.item().subFlowId);
  });

  public isSectionCollapsed(key: InspectorSectionKey): boolean {
    return this.collapsedSections().has(key);
  }

  public toggleSection(key: InspectorSectionKey): void {
    this.collapsedSections.update((prev) => {
      const next = new Set(prev);
      if (next.has(key)) {
        next.delete(key);
      } else {
        next.add(key);
      }
      return next;
    });
  }

  public hasDependency(depId: string): boolean {
    return (this.item().dependsOn ?? []).includes(depId);
  }

  public onTitleInput(event: Event): void {
    const value = (event.target as HTMLInputElement).value;
    const next = cloneWorkPackage(this.item());
    next.title = value;
    this.packageUpdated.emit(next);
  }

  public onInstructionInput(event: Event): void {
    const value = (event.target as HTMLTextAreaElement).value;
    const next = cloneWorkPackage(this.item());
    next.instruction = value;
    this.packageUpdated.emit(next);
  }

  public setAgentCount(count: number): void {
    const clamped = Math.max(1, Math.min(3, Math.round(count)));
    const next = cloneWorkPackage(this.item());
    next.agentCount = clamped;
    this.packageUpdated.emit(next);
  }

  public toggleRequireGate(): void {
    const next = cloneWorkPackage(this.item());
    next.requireGate = !next.requireGate;
    this.packageUpdated.emit(next);
  }

  public setPackageFanInMode(mode: FanInMode | 'inherit'): void {
    const next = cloneWorkPackage(this.item());
    next.fanInMode = mode === 'inherit' ? undefined : mode;
    this.packageUpdated.emit(next);
  }

  public onTargetFilesInput(event: Event): void {
    const raw = (event.target as HTMLTextAreaElement).value;
    this.targetFilesDraft.set({ id: this.item().id, text: raw });
    const next = cloneWorkPackage(this.item());
    next.targetFiles = parseTargetFileLines(raw);
    this.packageUpdated.emit(next);
  }

  public toggleDependency(depId: string): void {
    const next = cloneWorkPackage(this.item());
    const set = new Set(next.dependsOn);
    if (set.has(depId)) {
      set.delete(depId);
    } else {
      set.add(depId);
    }
    next.dependsOn = Array.from(set);
    this.packageUpdated.emit(next);
  }

  public inspectChangedFile(change: EpicFileChangeView): void {
    const ref =
      change.targetRef ||
      (change.candidateId ? `candidate/${change.candidateId}` : change.baseRef || 'main');
    this.requestFileInspect.emit({
      path: change.path,
      oldPath: change.oldPath,
      status: change.status,
      additions: change.additions,
      deletions: change.deletions,
      ref,
      baseRef: change.baseRef,
      candidateId: change.candidateId,
    });
  }

  public inspectTargetFile(path: string): void {
    const matchedChange = this.candidateChanges().find((change) => change.path === path);
    if (matchedChange) {
      this.inspectChangedFile(matchedChange);
      return;
    }

    const candId = this.item().candidateId;
    const fallbackBaseRef = this.candidateChanges()[0]?.baseRef;
    const ref = candId ? `candidate/${candId}` : fallbackBaseRef || 'main';
    this.requestFileInspect.emit({
      path,
      status: 'modified',
      ref,
      baseRef: fallbackBaseRef,
      candidateId: candId || undefined,
    });
  }
}