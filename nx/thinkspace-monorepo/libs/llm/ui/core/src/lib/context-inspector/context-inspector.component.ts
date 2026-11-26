import {
  Component,
  computed,
  effect,
  input,
  linkedSignal,
  output,
  signal,
} from '@angular/core';
import { CommonModule } from '@angular/common';
import {
  AttentionFocus,
  ContextStage,
  FileContextMetaData,
  PreviewContext,
} from '@org/llm-core-facade';

export type ContextInspectionMode = 'sent' | 'now' | 'compare';

export interface ContextRecipeTrajectoryEventView {
  id?: string;
  role: string;
  content: string;
}

export interface ContextRecipeWorkbenchItemView {
  path: string;
  content: string;
  tokenCount: number;
}

export interface ContextRecipeMapbookLayerView {
  layer: string;
  content: string;
}

export interface CompiledContextBundleView {
  persona: string;
  formattingConstraints: string;
  mapbookLayers: ContextRecipeMapbookLayerView[];
  longTermMemory: string[];
  workingMemory: ContextRecipeTrajectoryEventView[];
  catalyst: ContextRecipeTrajectoryEventView;
  workbench: ContextRecipeWorkbenchItemView[];
  activeTags: string[];
}

export interface ContextRecipeTokenSummaryView {
  rulesTokens: number;
  mapbookTokens: number;
  longTermTokens: number;
  workingMemTokens: number;
  catalystTokens: number;
  workbenchTokens: number;
  totalTokens: number;
}

export interface ContextRecipeMetaView {
  id: string;
  targetNodeId: string;
  catalystNodeId?: string;
  subGraphName: string;
  role: string;
  model: string;
  thinkState: string;
  configScope?: string;
  configBlobSha?: string;
  iteration: number;
  createdAt: string;
  workbenchHeads: Record<string, string>;
  primaryFocus: string[];
  relatedContext: string[];
  dormantLenses: string[];
  droppedNodeIds: string[];
  droppedFilePaths: string[];
  tokenSummary: ContextRecipeTokenSummaryView;
}

export interface ContextFileDeltaView {
  path: string;
  status: 'added' | 'removed' | 'modified' | string;
  oldTokens: number;
  newTokens: number;
}

export interface ContextRecipeDeltaView {
  identical: boolean;
  configChanged: boolean;
  oldConfigScope?: string;
  newConfigScope?: string;
  personaChanged: boolean;
  formattingChanged: boolean;
  changedMapbookLayers: string[];
  addedLongTermCount: number;
  removedLongTermCount: number;
  workingMemoryOldCount: number;
  workingMemoryNewCount: number;
  workingMemoryChanged: boolean;
  catalystChanged: boolean;
  fileDeltas: ContextFileDeltaView[];
  tokenDelta: number;
}

export interface ContextRecipeInspectionView {
  mode: string;
  recipe: ContextRecipeMetaView;
  asSent: CompiledContextBundleView;
  asNow?: CompiledContextBundleView;
  currentConfigScope?: string;
  currentConfigSha?: string;
  delta?: ContextRecipeDeltaView;
}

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
  imports: [CommonModule],
  templateUrl: './context-inspector.component.html',
})
export class ContextInspectorComponent {
  public context = input<PreviewContext | null>(null);
  public inspection = input<ContextRecipeInspectionView | null>(null);
  public preferredMode = input<ContextInspectionMode>('compare');
  public isLoadingInspection = input<boolean>(false);
  public inspectionError = input<string | null>(null);
  public allowExpandOverlay = input<boolean>(false);
  public showCloseButton = input<boolean>(false);
  public compact = input<boolean>(false);

  public approve = output<{
    retainedFilePaths: string[];
    retainedHistoryIndices: number[];
  }>();
  public reviewCancelled = output<void>();
  public copyFull = output<string>();
  public modeChange = output<ContextInspectionMode>();
  public expandToOverlay = output<ContextInspectionMode>();
  public closed = output<void>();

  public activeMode = signal<ContextInspectionMode>('compare');
  public copiedMarkdown = signal<boolean>(false);

  private copyTimer: ReturnType<typeof setTimeout> | null = null;

  constructor() {
    effect(() => {
      this.activeMode.set(this.preferredMode());
    });
  }

  public isInspectionMode = computed<boolean>(() => this.inspection() !== null);

  public isWorkerStage = computed<boolean>(() => {
    const insp = this.inspection();
    if (insp) {
      return (
        insp.recipe.role === 'worker' ||
        insp.recipe.role === 'synthesis' ||
        insp.recipe.role === 'synthesis_review'
      );
    }
    return this.context()?.stage === ContextStage.WORKER;
  });

  public activeBundle = computed<CompiledContextBundleView | null>(() => {
    const insp = this.inspection();
    if (!insp) return null;
    if (this.activeMode() === 'now' && insp.asNow) {
      return insp.asNow;
    }
    return insp.asSent;
  });

  public activeFocusView = computed<AttentionFocus>(() => {
    const insp = this.inspection();
    if (insp) {
      return {
        primaryFocus: insp.recipe.primaryFocus || [],
        relatedContext: insp.recipe.relatedContext || [],
        dormantLenses: insp.recipe.dormantLenses || [],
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
      const match = entry.match(ROLE_PREFIX_REGEX);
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
      return (bundle.workbench || []).map((w) => ({
        path: w.path,
        level: 'injected',
        tokenCount: w.tokenCount,
      }));
    }
    const files = this.context()?.fileContexts || [];
    return files.filter((f) => f.level === 'injected');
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
    return files.filter((f) => f.level === 'skeleton' || f.level === 'structural');
  });

  public retainedFiles = linkedSignal<Set<string>>(() => {
    return new Set(this.injectedFiles().map((f) => f.path));
  });

  public retainedHistory = linkedSignal<Set<number>>(() => {
    return new Set(this.historyEntries().map((entry) => entry.index));
  });

  public totalFileTokens = computed(() => {
    const insp = this.inspection();
    if (insp) {
      const summary =
        this.activeMode() === 'now' && insp.asNow
          ? this.computeBundleTokens(insp.asNow)
          : insp.recipe.tokenSummary.totalTokens;
      return summary;
    }
    const retained = this.retainedFiles();
    return this.injectedFiles().reduce((sum, file) => {
      return retained.has(file.path) ? sum + file.tokenCount : sum;
    }, 0);
  });

  private computeBundleTokens(b: CompiledContextBundleView): number {
    const est = (s: string) => (s ? Math.max(1, Math.floor(s.length / 4)) : 0);
    let total = est(b.persona) + est(b.formattingConstraints) + est(b.catalyst?.content || '');
    for (const l of b.mapbookLayers || []) total += est(l.content);
    for (const m of b.longTermMemory || []) total += est(m);
    for (const w of b.workingMemory || []) total += est(w.content);
    for (const f of b.workbench || []) total += f.tokenCount > 0 ? f.tokenCount : est(f.content);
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

  public onApprove(): void {
    const allHistory = this.context()?.recentHistory || [];

    if (this.isWorkerStage()) {
      this.approve.emit({
        retainedFilePaths: Array.from(this.retainedFiles()),
        retainedHistoryIndices: allHistory.map((_, index) => index),
      });
      return;
    }

    const retained = new Set(this.retainedHistory());
    allHistory.forEach((msg, index) => {
      if (msg.startsWith(CATALYST_PREFIX)) {
        retained.add(index);
      }
    });

    this.approve.emit({
      retainedFilePaths: Array.from(this.retainedFiles()),
      retainedHistoryIndices: Array.from(retained).sort((a, b) => a - b),
    });
  }

  public async onCopyAction(): Promise<void> {
    const insp = this.inspection();
    if (!insp) {
      this.copyFull.emit(this.context()?.previewId || '');
      return;
    }

    const targetBundle =
      this.activeMode() === 'now' && insp.asNow ? insp.asNow : insp.asSent;
    const formatted = [
      `# Context Bundle (${this.activeMode().toUpperCase()})`,
      `Role: ${insp.recipe.role} | ThinkState: ${insp.recipe.thinkState} | Model: ${insp.recipe.model}`,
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

    if (navigator?.clipboard?.writeText) {
      try {
        await navigator.clipboard.writeText(formatted);
        this.copiedMarkdown.set(true);
        if (this.copyTimer) clearTimeout(this.copyTimer);
        this.copyTimer = setTimeout(() => this.copiedMarkdown.set(false), 1800);
      } catch {
        // Fallback when clipboard permission is unavailable
      }
    }
    this.copyFull.emit(insp.recipe.id);
  }
}