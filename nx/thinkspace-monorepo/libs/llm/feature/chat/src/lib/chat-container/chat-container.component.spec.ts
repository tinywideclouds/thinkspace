import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ChangeDetectionStrategy, Component, input, output, signal } from '@angular/core';
import { By } from '@angular/platform-browser';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { UI_PREFERENCES_STORAGE_KEY } from '@org/core-ui';
import {
  ApplyStrategyInput,
  DEFAULT_SPACE_SETTINGS,
  SpaceStrategiesCatalog,
} from '@org/llm-domain-thinkspace';
import { ThinkspaceStateService } from '@org/llm-state-thinkspace';
import {
  ChatConnectionService,
  CognitiveStore,
  FlowStore,
  TimelineFacade,
} from '@org/llm-state-chat';
import { CognitiveGraphComponent } from '@org/llm-ui-cognitive-graph';
import { FocusHudComponent, HudTagCommandEvent } from '@org/llm-ui-hud';
import { LinearFeedComponent } from '../linear-feed/linear-feed.component';
import { ChatComposerComponent } from '../chat-composer/chat-composer.component';
import { ChatSidePanelComponent } from '../chat-side-panel/chat-side-panel.component';
import { ChatModalsComponent } from '../chat-modals/chat-modals.component';
import { ChatDagObservatoryComponent } from '../chat-dag-observatory/chat-dag-observatory.component';
import { ChatContainerComponent, RIGHT_PANEL_STORAGE_KEY } from './chat-container.component';

@Component({
  selector: 'feature-linear-feed',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: '',
})
class MockLinearFeedComponent {
  suppressBuiltinToc = input<boolean>(false);
}

@Component({
  selector: 'llm-cognitive-graph',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: '',
})
class MockCognitiveGraphComponent {
  digests = input<unknown>();
  focus = input<unknown>();
  activeFeed = input<unknown>();
  flowStates = input<unknown>();
  inspectFlow = output<unknown>();
  viewGraph = output<string>();
}

@Component({
  selector: 'llm-focus-hud',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: '',
})
class MockFocusHudComponent {
  focus = input<unknown>();
  tagState = input<unknown>();
  tagWarmTurns = input<number>(0);
  activeHoverTag = input<unknown>();
  activeTagFilters = input<unknown>();
  tagFilterMode = input<'visual' | 'context'>('visual');
  effectiveStrategy = input<unknown>();
  strategyPresets = input<unknown>([]);
  isApplyingStrategy = input<boolean>(false);
  tagHovered = output<string | null>();
  tagClicked = output<string>();
  tagFilterModeChanged = output<'visual' | 'context'>();
  tagCommandRequested = output<HudTagCommandEvent>();
  chatStrategyApplied = output<ApplyStrategyInput>();
}

@Component({
  selector: 'feature-chat-composer',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: '<textarea></textarea>',
})
class MockChatComposerComponent {}

@Component({
  selector: 'feature-chat-side-panel',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: '',
})
class MockChatSidePanelComponent {
  workbenchFileRequested = output<string>();
}

@Component({
  selector: 'feature-chat-modals',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: '',
})
class MockChatModalsComponent {}

@Component({
  selector: 'feature-chat-dag-observatory',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: '',
})
class MockChatDagObservatoryComponent {}

describe('ChatContainerComponent', () => {
  let component: ChatContainerComponent;
  let fixture: ComponentFixture<ChatContainerComponent>;

  const loadSpaceSettingsSpy = vi.fn().mockResolvedValue(DEFAULT_SPACE_SETTINGS);
  const loadStrategiesSpy = vi.fn().mockResolvedValue(null);
  const applyStrategySpy = vi.fn().mockResolvedValue(null);
  const loadShortcutsSpy = vi.fn().mockResolvedValue([]);
  const submitPromptSpy = vi.fn();
  const requestOpenInWorkbenchSpy = vi.fn();
  const dispatchContextFocusSpy = vi.fn();
  const isFocusModeSig = signal(false);
  const tagFilterModeSig = signal<'visual' | 'context'>('visual');
  const viewModeSig = signal<'linear' | 'cognitive'>('linear');
  const strategiesCatalogSig = signal<SpaceStrategiesCatalog | null>(null);

  beforeEach(async () => {
    vi.clearAllMocks();
    globalThis.localStorage?.removeItem(UI_PREFERENCES_STORAGE_KEY);
    globalThis.localStorage?.removeItem(RIGHT_PANEL_STORAGE_KEY);
    isFocusModeSig.set(false);
    tagFilterModeSig.set('visual');
    viewModeSig.set('linear');
    strategiesCatalogSig.set(null);

    await TestBed.configureTestingModule({
      imports: [ChatContainerComponent],
      providers: [
        {
          provide: ChatConnectionService,
          useValue: {
            submitPrompt: submitPromptSpy,
          },
        },
        {
          provide: FlowStore,
          useValue: {
            inspectedGraphId: signal(null),
            inspectedFlow: signal(null),
          },
        },
        {
          provide: CognitiveStore,
          useValue: {
            pendingContextReview: signal(null),
          },
        },
        {
          provide: ThinkspaceStateService,
          useValue: {
            activeSpaceId: signal('space-1'),
            activeChatId: signal('chat-1'),
            strategiesCatalog: strategiesCatalogSig,
            isApplyingStrategy: signal(false),
            loadSpaceSettings: loadSpaceSettingsSpy,
            loadStrategies: loadStrategiesSpy,
            applyStrategy: applyStrategySpy,
            loadShortcuts: loadShortcutsSpy,
          },
        },
        {
          provide: TimelineFacade,
          useValue: {
            viewMode: viewModeSig,
            fontScale: signal(100),
            hoveredTag: signal(null),
            activeFocus: signal(null),
            activeTagState: signal(null),
            tagWarmTurns: signal(0),
            activeTagFilters: signal(new Set<string>()),
            activeDigests: signal({}),
            rawFeed: signal([]),
            flowStates: signal(new Map()),
            modalRecipeInspection: signal(null),
            setHoveredTag: vi.fn(),
            toggleTagFilter: vi.fn(),
            dispatchContextFocus: dispatchContextFocusSpy,
            inspectFlow: vi.fn(),
            viewGraph: vi.fn(),
            requestOpenInWorkbench: requestOpenInWorkbenchSpy,
            uiSettings: {
              isFocusMode: isFocusModeSig,
              tagFilterMode: tagFilterModeSig,
            },
          },
        },
      ],
    })
      .overrideComponent(ChatContainerComponent, {
        remove: {
          imports: [
            FocusHudComponent,
            LinearFeedComponent,
            CognitiveGraphComponent,
            ChatComposerComponent,
            ChatSidePanelComponent,
            ChatModalsComponent,
            ChatDagObservatoryComponent,
          ],
        },
        add: {
          imports: [
            MockFocusHudComponent,
            MockLinearFeedComponent,
            MockCognitiveGraphComponent,
            MockChatComposerComponent,
            MockChatSidePanelComponent,
            MockChatModalsComponent,
            MockChatDagObservatoryComponent,
          ],
        },
      })
      .compileComponents();

    fixture = TestBed.createComponent(ChatContainerComponent);
    component = fixture.componentInstance;
    fixture.detectChanges();
  });

  it('hydrates space settings, strategies, and shortcuts, wires FocusHud tag commands + chat strategy + filter mode, and forwards side-panel file requests', async () => {
    expect(loadSpaceSettingsSpy).toHaveBeenCalledWith('space-1');
    expect(loadStrategiesSpy).toHaveBeenCalledWith('space-1', 'chat-1');
    expect(loadShortcutsSpy).toHaveBeenCalledWith({
      spaceId: 'space-1',
      chatId: 'chat-1',
    });

    expect(fixture.debugElement.query(By.directive(MockChatComposerComponent))).toBeTruthy();
    expect(fixture.debugElement.query(By.directive(MockChatModalsComponent))).toBeTruthy();
    expect(fixture.debugElement.query(By.directive(MockChatDagObservatoryComponent))).toBeTruthy();

    const hudDebug = fixture.debugElement.query(By.directive(MockFocusHudComponent));
    const hudInst = hudDebug.componentInstance as MockFocusHudComponent;

    hudInst.tagFilterModeChanged.emit('context');
    expect(tagFilterModeSig()).toBe('context');
    expect(dispatchContextFocusSpy).toHaveBeenCalledTimes(1);

    hudInst.tagCommandRequested.emit({
      kind: 'set',
      commandText: '/tag set sinners, southern-gothic',
    });
    expect(submitPromptSpy).toHaveBeenCalledWith('/tag set sinners, southern-gothic');

    hudInst.chatStrategyApplied.emit({
      scope: 'chat',
      presetId: 'episodic_salon',
      pinnedTags: ['film'],
    });
    await fixture.whenStable();
    expect(applyStrategySpy).toHaveBeenCalledWith({
      scope: 'chat',
      presetId: 'episodic_salon',
      pinnedTags: ['film'],
    });

    const fileSpy = vi.spyOn(component.workbenchFileRequested, 'emit');
    const sidePanel = fixture.debugElement.query(By.directive(MockChatSidePanelComponent));
    (sidePanel.componentInstance as MockChatSidePanelComponent).workbenchFileRequested.emit(
      'docs/hymn.md'
    );
    expect(fileSpy).toHaveBeenCalledWith('docs/hymn.md');
    expect(requestOpenInWorkbenchSpy).toHaveBeenCalledWith('docs/hymn.md');
  });

  it('toggles the right panel and switches between LinearFeed and CognitiveGraph', () => {
    expect(component.isRightPanelOpen()).toBe(true);
    expect(fixture.debugElement.query(By.directive(MockChatSidePanelComponent))).toBeTruthy();

    const toggleBtn = fixture.nativeElement.querySelector(
      'button[aria-label="Toggle Workbench and Logs panel"]'
    ) as HTMLButtonElement;
    toggleBtn.click();
    fixture.detectChanges();

    expect(component.isRightPanelOpen()).toBe(false);
    expect(fixture.debugElement.query(By.directive(MockChatSidePanelComponent))).toBeNull();

    viewModeSig.set('cognitive');
    fixture.detectChanges();
    expect(fixture.debugElement.query(By.directive(MockCognitiveGraphComponent))).toBeTruthy();
  });

  it('toggles Full Focus mode via Ctrl+\\ and exits cleanly on Escape outside form inputs', () => {
    document.dispatchEvent(
      new KeyboardEvent('keydown', { key: '\\', ctrlKey: true, bubbles: true })
    );
    fixture.detectChanges();

    expect(component.isFocusMode()).toBe(true);
    expect(fixture.debugElement.query(By.directive(MockFocusHudComponent))).toBeNull();
    expect(fixture.debugElement.query(By.directive(MockChatSidePanelComponent))).toBeNull();

    const textarea = fixture.nativeElement.querySelector('textarea') as HTMLTextAreaElement;
    textarea.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    fixture.detectChanges();
    expect(component.isFocusMode()).toBe(true);

    document.body.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    fixture.detectChanges();
    expect(component.isFocusMode()).toBe(false);
  });
});