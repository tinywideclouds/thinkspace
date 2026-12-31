import {
  ChangeDetectionStrategy,
  Component,
  computed,
  effect,
  inject,
  input,
  output,
  signal,
  untracked,
} from '@angular/core';
import {
  LEGACY_RIGHT_PANEL_STORAGE_KEY,
  loadUiPreferences,
  patchUiPreferences,
} from '@org/core-ui';
import { ContextStage } from '@org/llm-domain-chat';
import {
  ApplyStrategyInput,
  GraphStrategyConfig,
  StrategyPreset,
} from '@org/llm-domain-thinkspace';
import { ThinkspaceStateService } from '@org/llm-state-thinkspace';
import {
  ChatConnectionService,
  CognitiveStore,
  FlowStore,
  TimelineFacade,
} from '@org/llm-state-chat';
import { CognitiveGraphComponent } from '@org/llm-ui-cognitive-graph';
import {
  FocusHudComponent,
  HudTagCommandEvent,
} from '@org/llm-ui-hud';
import { LinearFeedComponent } from '../linear-feed/linear-feed.component';
import { ChatComposerComponent } from '../chat-composer/chat-composer.component';
import { ChatSidePanelComponent } from '../chat-side-panel/chat-side-panel.component';
import { ChatModalsComponent } from '../chat-modals/chat-modals.component';
import { ChatDagObservatoryComponent } from '../chat-dag-observatory/chat-dag-observatory.component';

export const RIGHT_PANEL_STORAGE_KEY = LEGACY_RIGHT_PANEL_STORAGE_KEY;
const EMPTY_TAG_FILTERS: ReadonlySet<string> = new Set<string>();

@Component({
  selector: 'feature-chat',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  imports: [
    FocusHudComponent,
    LinearFeedComponent,
    CognitiveGraphComponent,
    ChatComposerComponent,
    ChatSidePanelComponent,
    ChatModalsComponent,
    ChatDagObservatoryComponent,
  ],
  templateUrl: './chat-container.component.html',
  styleUrl: './chat-container.component.scss',
  host: {
    class: 'block h-full w-full relative',
    '(document:keydown)': 'onDocumentKeydown($event)',
  },
})
export class ChatContainerComponent {
  public suppressBuiltinToc = input<boolean>(true);
  public workbenchFileRequested = output<string>();

  public connection = inject(ChatConnectionService, { optional: true });
  public flow = inject(FlowStore);
  public cognitive = inject(CognitiveStore);
  public workspaceState = inject(ThinkspaceStateService);
  public timelineFacade = inject(TimelineFacade);

  public isRightPanelOpen = signal<boolean>(loadUiPreferences().shell.rightPanelOpen);
  private fallbackFocusMode = signal<boolean>(false);

  public isFocusMode = computed<boolean>(
    () =>
      this.timelineFacade.isFocusMode?.() ??
      this.timelineFacade.uiSettings?.isFocusMode?.() ??
      this.fallbackFocusMode()
  );

  public activeTagFilters = computed<ReadonlySet<string>>(
    () => this.timelineFacade.activeTagFilters?.() ?? EMPTY_TAG_FILTERS
  );

  public tagFilterMode = computed<'visual' | 'context'>(
    () => this.timelineFacade.uiSettings?.tagFilterMode?.() ?? 'visual'
  );

  public effectiveStrategy = computed<GraphStrategyConfig | null>(
    () => this.workspaceState.strategiesCatalog?.()?.effectiveStrategy ?? null
  );

  public strategyPresets = computed<ReadonlyArray<StrategyPreset>>(
    () => this.workspaceState.strategiesCatalog?.()?.presets ?? []
  );

  public isApplyingStrategy = computed<boolean>(
    () => Boolean(this.workspaceState.isApplyingStrategy?.())
  );

  constructor() {
    effect(() => {
      const spaceId = this.workspaceState.activeSpaceId();
      const chatId = this.workspaceState.activeChatId();
      if (!spaceId) return;

      untracked(() => {
        void this.workspaceState.loadSpaceSettings(spaceId);
        void this.workspaceState.loadStrategies?.(spaceId, chatId);
        void this.workspaceState.loadShortcuts({ spaceId, chatId });
      });
    });
  }

  public onTagFilterModeChanged(mode: 'visual' | 'context'): void {
    this.timelineFacade.uiSettings?.tagFilterMode?.set(mode);
    if (mode === 'context') {
      this.timelineFacade.dispatchContextFocus?.();
    }
  }

  public onHudTagCommandRequested(ev: HudTagCommandEvent): void {
    const cmd = ev.commandText.trim();
    if (!cmd) return;
    this.connection?.submitPrompt(cmd);
  }

  public async onChatStrategyApplied(input: ApplyStrategyInput): Promise<void> {
    if (!this.workspaceState.applyStrategy) return;
    await this.workspaceState.applyStrategy({
      ...input,
      scope: 'chat',
    });
  }

  public onSidePanelFileRequested(path: string): void {
    if (!path) return;
    this.workbenchFileRequested.emit(path);
    this.timelineFacade.requestOpenInWorkbench?.(path);
  }

  public toggleRightPanel(): void {
    const next = !this.isRightPanelOpen();
    this.isRightPanelOpen.set(next);
    patchUiPreferences((cur) => ({
      ...cur,
      shell: {
        ...cur.shell,
        rightPanelOpen: next,
      },
    }));
  }

  public toggleFocusMode(): void {
    const next = !this.isFocusMode();
    if (this.timelineFacade.setFocusMode) {
      this.timelineFacade.setFocusMode(next);
    } else if (this.timelineFacade.uiSettings?.isFocusMode) {
      this.timelineFacade.uiSettings.isFocusMode.set(next);
      if (next) {
        this.timelineFacade.viewMode.set('linear');
      }
    } else {
      this.fallbackFocusMode.set(next);
    }
  }

  public onDocumentKeydown(event: KeyboardEvent): void {
    if ((event.ctrlKey || event.metaKey) && event.key === '\\') {
      event.preventDefault();
      this.toggleFocusMode();
      return;
    }

    if (event.key === 'Escape' && !event.defaultPrevented && this.isFocusMode()) {
      const target = event.target as HTMLElement | null;
      const tagName = target?.tagName?.toLowerCase();
      if (tagName === 'textarea' || tagName === 'input' || tagName === 'select') {
        return;
      }
      if (
        this.flow.inspectedGraphId() !== null ||
        this.flow.inspectedFlow() !== null ||
        this.timelineFacade.modalRecipeInspection() !== null ||
        (this.cognitive.pendingContextReview() !== null &&
          this.cognitive.pendingContextReview()?.stage !== ContextStage.WORKER)
      ) {
        return;
      }
      event.preventDefault();
      this.toggleFocusMode();
    }
  }

  public fontScaleRatio(): number {
    return (this.timelineFacade.fontScale?.() ?? 100) / 100;
  }
}