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
import { ContextStage } from '@org/llm-domain-chat';
import { ThinkspaceStateService } from '@org/llm-state-thinkspace';
import {
  CognitiveStore,
  FlowStore,
  TimelineFacade,
} from '@org/llm-state-chat';
import { CognitiveGraphComponent } from '@org/llm-ui-cognitive-graph';
import { FocusHudComponent } from '@org/llm-ui-hud';
import { LinearFeedComponent } from '../linear-feed/linear-feed.component';
import { ChatComposerComponent } from '../chat-composer/chat-composer.component';
import { ChatSidePanelComponent } from '../chat-side-panel/chat-side-panel.component';
import { ChatModalsComponent } from '../chat-modals/chat-modals.component';
import { ChatDagObservatoryComponent } from '../chat-dag-observatory/chat-dag-observatory.component';

export const RIGHT_PANEL_STORAGE_KEY = 'llm.shell.rightPanelOpen';

function loadInitialRightPanelOpen(): boolean {
  try {
    const raw = globalThis.localStorage?.getItem(RIGHT_PANEL_STORAGE_KEY);
    if (raw === 'false') return false;
    return true;
  } catch {
    return true;
  }
}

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

  public flow = inject(FlowStore);
  public cognitive = inject(CognitiveStore);
  public workspaceState = inject(ThinkspaceStateService);
  public timelineFacade = inject(TimelineFacade);

  public isRightPanelOpen = signal<boolean>(loadInitialRightPanelOpen());
  private fallbackFocusMode = signal<boolean>(false);

  public isFocusMode = computed<boolean>(
    () =>
      this.timelineFacade.isFocusMode?.() ??
      this.timelineFacade.uiSettings?.isFocusMode?.() ??
      this.fallbackFocusMode()
  );

  constructor() {
    effect(() => {
      const spaceId = this.workspaceState.activeSpaceId();
      const chatId = this.workspaceState.activeChatId();
      if (!spaceId) return;

      untracked(() => {
        void this.workspaceState.loadSpaceSettings(spaceId);
        void this.workspaceState.loadShortcuts({ spaceId, chatId });
      });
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
    try {
      globalThis.localStorage?.setItem(RIGHT_PANEL_STORAGE_KEY, String(next));
    } catch {
      // Ignore storage errors in restricted environments
    }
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