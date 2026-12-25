import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  ElementRef,
  computed,
  effect,
  inject,
  input,
  linkedSignal,
  output,
  signal,
  viewChild,
} from '@angular/core';
import {
  AttentionFocus,
  CompiledThinkBundle,
  ContextRecipeComparison,
  ContextRecipeDelta,
  ContextRecipeMeta,
  ContextStage,
  FileContextDelta,
  FileContextMetaData,
  PreviewContext,
  RecipeMapbookLayer,
  RecipeTokenSummary,
  RecipeTrajectoryEvent,
  RecipeWorkbenchItem,
} from '@org/llm-domain-chat';

export type ContextInspectionMode = 'sent' | 'now' | 'compare';

export interface ContextApprovalEvent {
  retainedFilePaths: string[];
  retainedHistoryIndices: number[];
  retainedDigestIndices?: number[];
  branchInstructions?: Record<string, string>;
}

// Re-export view aliases mapped directly to @org/llm-domain-chat domain types
export type ContextRecipeTrajectoryEventView = RecipeTrajectoryEvent;
export type ContextRecipeWorkbenchItemView = RecipeWorkbenchItem;
export type ContextRecipeMapbookLayerView = RecipeMapbookLayer;
export type CompiledContextBundleView = CompiledThinkBundle;
export type ContextRecipeTokenSummaryView = RecipeTokenSummary;
export type ContextRecipeMetaView = ContextRecipeMeta;
export type ContextFileDeltaView = FileContextDelta;
export type ContextRecipeDeltaView = ContextRecipeDelta;
export type ContextRecipeInspectionView = ContextRecipeComparison;

const CATALYST_PREFIX = '[catalyst] ';
const ROLE_PREFIX_REGEX = /^\[([^\]]+)\]\s*(.*)$/s;

export interface HistoryEntry {
  index: number;
  text: string;
}

export interface SubAgentTaskPreview {
  agentId: string;
  instruction: string;
}

@Component({
  selector: 'llm-context-inspector',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './context-inspector.component.html',
})
export class ContextInspectorComponent {
  private destroyRef = inject(DestroyRef);
  private approveButton = viewChild<ElementRef<HTMLButtonElement>>('approveButton');

  public context = input<PreviewContext | null>(null);
  public inspection = input<ContextRecipeInspectionView | null>(null);
  public preferredMode = input<ContextInspectionMode>('compare');
  public isLoadingInspection = input<boolean>(false);
  public inspectionError = input<string | null>(null);
  public allowExpandOverlay = input<boolean>(false);
  public showCloseButton = input<boolean>(false);
  public compact = input<boolean>(false);

  public approve = output<ContextApprovalEvent>();
  public reviewCancelled = output<void>();
  public copyFull = output<string>();
  public modeChange = output<ContextInspectionMode>();
  public expandToOverlay = output<ContextInspectionMode>();
  public closed = output<void>();

  public activeMode = linkedSignal<ContextInspectionMode>(() => this.preferredMode());
  public copiedMarkdown = signal<boolean>(false);

  public editedTaskInstructions = linkedSignal<PreviewContext | null, Record<string, string>>({
    source: this.context,
    computation: () => ({}),
  });

  public editingTaskAgentIds = linkedSignal<PreviewContext | null, Set<string>>({
    source: this.context,
    computation: () => new Set(),
  });

  private copyTimer: ReturnType<typeof setTimeout> | null = null;
  private lastFocusedContextRef: PreviewContext | null = null;

  constructor() {
    effect(() => {
      const ctx = this.context();
      const recipe = this.inspection();
      const btn = this.approveButton()?.nativeElement;

      if (!ctx || recipe) {
        this.lastFocusedContextRef = null;
        return;
      }

      if (btn && this.lastFocusedContextRef !== ctx) {
        this.lastFocusedContextRef = ctx;
        queueMicrotask(() => btn.focus());
      }
    });

    this.destroyRef.onDestroy(() => {
      if (this.copyTimer !== null) {
        clearTimeout(this.copyTimer);
        this.copyTimer = null;
      }
    });
  }

  public isInspectionMode = computed<boolean>(() => this.inspection() !== null);

  public isWorkerStage = computed<boolean>(() => {
    const recipeInspection = this.inspection();
    if (recipeInspection) {
      return (
        recipeInspection.recipe.role === 'worker' ||
        recipeInspection.recipe.role === 'synthesis' ||
        recipeInspection.recipe.role === 'challenger' ||
        recipeInspection.recipe.role === 'synthesis_review'
      );
    }
    return this.context()?.stage === ContextStage.WORKER;
  });

  public activeBundle = computed<CompiledContextBundleView | null>(() => {
    const recipeInspection = this.inspection();
    if (!recipeInspection) return null;
    if (this.activeMode() === 'now' && recipeInspection.asNow) {
      return recipeInspection.asNow;
    }
    return recipeInspection.asSent;
  });

  public cacheHitPercent = computed<number | null>(() => {
    const summary = this.inspection()?.recipe.tokenSummary;
    if (!summary?.cachedTokens || summary.cachedTokens <= 0) {
      return null;
    }
    const denom = summary.promptTokens && summary.promptTokens > 0 ? summary.promptTokens : 0;
    if (denom <= 0) {
      return null;
    }
    return Math.min(100, Math.round((summary.cachedTokens / denom) * 100));
  });

  public activeFocusView = computed<AttentionFocus>(() => {
    const recipeInspection = this.inspection();
    if (recipeInspection) {
      return {
        primaryFocus: recipeInspection.recipe.primaryFocus || [],
        relatedContext: recipeInspection.recipe.relatedContext || [],
        dormantLenses: recipeInspection.recipe.dormantLenses || [],
      };
    }
    return (
      this.context()?.focus || {
        primaryFocus: [],
        relatedContext: [],
        dormantLenses: [],
      }
    );
  });

  public prompt = computed<string>(() => {
    if (this.isWorkerStage()) {
      return '';
    }
    const bundle = this.activeBundle();
    if (bundle) {
      return bundle.catalyst?.content || '';
    }
    const history = this.context()?.recentHistory || [];
    const catalystEntry = history.find((msg) => msg.startsWith(CATALYST_PREFIX));
    return catalystEntry ? catalystEntry.slice(CATALYST_PREFIX.length) : '';
  });

  public workerTasks = computed<SubAgentTaskPreview[]>(() => {
    if (!this.isWorkerStage()) {
      return [];
    }
    const bundle = this.activeBundle();
    if (bundle) {
      const list: SubAgentTaskPreview[] = [];
      bundle.workingMemory.forEach((ev, idx) => {
        if (ev.content) {
          list.push({ agentId: ev.role || `agent-${idx + 1}`, instruction: ev.content });
        }
      });
      if (bundle.catalyst?.content) {
        list.push({
          agentId: bundle.catalyst.role || `agent-${list.length + 1}`,
          instruction: bundle.catalyst.content,
        });
      }
      return list;
    }
    const history = this.context()?.recentHistory || [];
    return history.map((entry, idx) => {
      if (entry.startsWith(CATALYST_PREFIX)) {
        return {
          agentId: `agent-${idx + 1}`,
          instruction: entry.slice(CATALYST_PREFIX.length),
        };
      }
      const match = ROLE_PREFIX_REGEX.exec(entry);
      if (match) {
        return {
          agentId: match[1],
          instruction: match[2],
        };
      }
      return {
        agentId: `agent-${idx + 1}`,
        instruction: entry,
      };
    });
  });

  public isEditingWorkerTask(agentId: string): boolean {
    return this.editingTaskAgentIds().has(agentId);
  }

  public toggleEditWorkerTask(agentId: string): void {
    this.editingTaskAgentIds.update((prev) => {
      const next = new Set(prev);
      if (next.has(agentId)) {
        next.delete(agentId);
      } else {
        next.add(agentId);
      }
      return next;
    });
  }

  public effectiveTaskInstruction(task: SubAgentTaskPreview): string {
    const edits = this.editedTaskInstructions();
    if (Object.prototype.hasOwnProperty.call(edits, task.agentId)) {
      return edits[task.agentId];
    }
    return task.instruction;
  }

  public onWorkerTaskInput(agentId: string, event: Event): void {
    const value = (event.target as HTMLTextAreaElement).value;
    this.editedTaskInstructions.update((prev) => ({
      ...prev,
      [agentId]: value,
    }));
  }

  public historyEntries = computed<HistoryEntry[]>(() => {
    if (this.isWorkerStage()) {
      return [];
    }
    const bundle = this.activeBundle();
    if (bundle) {
      return bundle.workingMemory
        .filter((ev) => ev.content && ev.role !== 'system')
        .map((ev, index) => ({
          index,
          text: `[${ev.role}] ${ev.content}`,
        }));
    }
    const history = this.context()?.recentHistory || [];
    return history
      .map((text, index) => ({ index, text }))
      .filter((entry) => !entry.text.startsWith(CATALYST_PREFIX));
  });

  public systemPromptText = computed<string>(() => {
    const bundle = this.activeBundle();
    if (bundle) {
      const parts: string[] = [];
      if (bundle.persona) parts.push(bundle.persona);
      if (bundle.formattingConstraints) {
        parts.push(`[Formatting Constraints]\n${bundle.formattingConstraints}`);
      }
      return parts.join('\n\n');
    }
    return this.context()?.managerSystemPrompt || '';
  });

  public stableMemoryItems = computed<string[]>(() => {
    return this.activeBundle()?.stableMemory || [];
  });

  public recalledMemoryItems = computed<string[]>(() => {
    return this.activeBundle()?.recalledMemory || [];
  });

  public hasPartitionedMemory = computed<boolean>(
    () => this.stableMemoryItems().length > 0 || this.recalledMemoryItems().length > 0
  );

  public longTermMemoryItems = computed<string[]>(() => {
    const bundle = this.activeBundle();
    if (bundle) {
      return bundle.longTermMemory || [];
    }
    return this.context()?.longTermMemory || [];
  });

  public injectedFiles = computed<FileContextMetaData[]>(() => {
    const bundle = this.activeBundle();
    if (bundle) {
      return (bundle.workbench || []).map((workbenchItem) => ({
        path: workbenchItem.path,
        level: 'injected',
        tokenCount: workbenchItem.tokenCount,
      }));
    }
    const files = this.context()?.fileContexts || [];
    return files.filter((fileItem) => fileItem.level === 'injected');
  });

  public mapbookFiles = computed<FileContextMetaData[]>(() => {
    const bundle = this.activeBundle();
    if (bundle) {
      return (bundle.mapbookLayers || []).map((layer) => ({
        path: layer.layer,
        level: 'structural',
        tokenCount: Math.max(1, Math.ceil(layer.content.length / 4)),
      }));
    }
    const files = this.context()?.fileContexts || [];
    return files.filter(
      (fileItem) => fileItem.level === 'skeleton' || fileItem.level === 'structural'
    );
  });

  public retainedFiles = linkedSignal<Set<string>>(() => {
    return new Set(this.injectedFiles().map((fileItem) => fileItem.path));
  });

  public retainedHistory = linkedSignal<Set<number>>(() => {
    return new Set(this.historyEntries().map((entry) => entry.index));
  });

  public retainedDigests = linkedSignal<Set<number>>(() => {
    return new Set(this.longTermMemoryItems().map((_, index) => index));
  });

  public totalFileTokens = computed<number>(() => {
    const recipeInspection = this.inspection();
    if (recipeInspection) {
      return this.activeMode() === 'now' && recipeInspection.asNow
        ? this.computeBundleTokens(recipeInspection.asNow)
        : recipeInspection.recipe.tokenSummary.totalTokens;
    }
    const retained = this.retainedFiles();
    return this.injectedFiles().reduce((sum, file) => {
      return retained.has(file.path) ? sum + file.tokenCount : sum;
    }, 0);
  });

  private computeBundleTokens(bundle: CompiledContextBundleView): number {
    const est = (text: string) => (text ? Math.max(1, Math.floor(text.length / 4)) : 0);
    let total =
      est(bundle.persona) +
      est(bundle.formattingConstraints) +
      est(bundle.catalyst?.content || '');
    for (const layer of bundle.mapbookLayers || []) total += est(layer.content);
    for (const mem of bundle.longTermMemory || []) total += est(mem);
    for (const wm of bundle.workingMemory || []) total += est(wm.content);
    for (const fileItem of bundle.workbench || []) {
      total += fileItem.tokenCount > 0 ? fileItem.tokenCount : est(fileItem.content);
    }
    return total;
  }

  public selectMode(mode: ContextInspectionMode): void {
    this.activeMode.set(mode);
    this.modeChange.emit(mode);
  }

  public toggleFile(path: string): void {
    const current = new Set(this.retainedFiles());
    if (current.has(path)) {
      current.delete(path);
    } else {
      current.add(path);
    }
    this.retainedFiles.set(current);
  }

  public toggleHistory(index: number): void {
    const current = new Set(this.retainedHistory());
    if (current.has(index)) {
      current.delete(index);
    } else {
      current.add(index);
    }
    this.retainedHistory.set(current);
  }

  public toggleDigest(index: number): void {
    const current = new Set(this.retainedDigests());
    if (current.has(index)) {
      current.delete(index);
    } else {
      current.add(index);
    }
    this.retainedDigests.set(current);
  }

  public onApprove(): void {
    const allHistory = this.context()?.recentHistory || [];
    const totalDigests = this.longTermMemoryItems().length;
    const retainedDigests = this.retainedDigests();
    const digestsPruned = totalDigests > 0 && retainedDigests.size < totalDigests;

    if (this.isWorkerStage()) {
      const edits = this.editedTaskInstructions();
      const modifiedInstructions: Record<string, string> = {};
      for (const task of this.workerTasks()) {
        if (Object.prototype.hasOwnProperty.call(edits, task.agentId)) {
          const trimmed = edits[task.agentId].trim();
          if (trimmed && trimmed !== task.instruction.trim()) {
            modifiedInstructions[task.agentId] = trimmed;
          }
        }
      }

      const payload: ContextApprovalEvent = {
        retainedFilePaths: Array.from(this.retainedFiles()),
        retainedHistoryIndices: allHistory.map((_, index) => index),
      };
      if (digestsPruned) {
        payload.retainedDigestIndices = Array.from(retainedDigests).sort((a, b) => a - b);
      }
      if (Object.keys(modifiedInstructions).length > 0) {
        payload.branchInstructions = modifiedInstructions;
      }
      this.approve.emit(payload);
      return;
    }

    const retained = new Set(this.retainedHistory());
    allHistory.forEach((msg, index) => {
      if (msg.startsWith(CATALYST_PREFIX)) {
        retained.add(index);
      }
    });

    const payload: ContextApprovalEvent = {
      retainedFilePaths: Array.from(this.retainedFiles()),
      retainedHistoryIndices: Array.from(retained).sort((a, b) => a - b),
    };
    if (digestsPruned) {
      payload.retainedDigestIndices = Array.from(retainedDigests).sort((a, b) => a - b);
    }
    this.approve.emit(payload);
  }

  public async onCopyAction(): Promise<void> {
    const recipeInspection = this.inspection();
    if (!recipeInspection) {
      this.copyFull.emit(this.context()?.previewId || '');
      return;
    }

    const rec = recipeInspection.recipe;
    const targetBundle =
      this.activeMode() === 'now' && recipeInspection.asNow
        ? recipeInspection.asNow
        : recipeInspection.asSent;
    const metaParts = [
      `Role: ${rec.role}`,
      ...(rec.intention ? [`Intention: ${rec.intention}`] : []),
      `ThinkState: ${rec.thinkState}`,
      `Model: ${rec.model}`,
      ...(rec.thinking ? [`Thinking: ${rec.thinking}`] : []),
      ...(rec.contextStrategy ? [`Strategy: ${rec.contextStrategy}`] : []),
      ...(rec.routerMode ? [`Router: ${rec.routerMode}`] : []),
    ];
    const formatted = [
      `# Context Bundle (${this.activeMode().toUpperCase()})`,
      metaParts.join(' | '),
      ...(rec.routingReason ? [`Routing Reason: ${rec.routingReason}`] : []),
      '',
      '## System Rules',
      targetBundle.persona,
      '',
      '## Long-Term Memory',
      ...(targetBundle.longTermMemory || []),
      '',
      '## Catalyst',
      targetBundle.catalyst?.content || '',
    ].join('\n');

    if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
      try {
        await navigator.clipboard.writeText(formatted);
        this.copiedMarkdown.set(true);
        if (this.copyTimer !== null) {
          clearTimeout(this.copyTimer);
        }
        this.copyTimer = setTimeout(() => {
          this.copiedMarkdown.set(false);
          this.copyTimer = null;
        }, 1800);
      } catch {
        // Fallback when clipboard permission is unavailable
      }
    }
  }
}