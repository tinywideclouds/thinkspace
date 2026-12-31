import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ChangeDetectionStrategy, Component, input, output, signal } from '@angular/core';
import { Router, RouterOutlet, provideRouter } from '@angular/router';
import { By } from '@angular/platform-browser';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import {
  DEFAULT_SPACE_SETTINGS,
  SpaceStrategiesCatalog,
} from '@org/llm-domain-thinkspace';
import { ThinkspaceStateService } from '@org/llm-state-thinkspace';
import { WorkbenchService } from '@org/llm-state-workbench';
import {
  ChatConnectionService,
  ChatSessionCoordinator,
  TimelineFacade,
} from '@org/llm-state-chat';
import { LeftDrawerComponent } from '@org/core-ui';
import { ChatListPanelComponent } from '@org/llm-ui-chat';
import {
  SpaceSettingsModalComponent,
  ThinkspaceHeaderComponent,
} from '@org/llm-ui-thinkspace';
import { DigestTocDrawerComponent } from '@org/llm-ui-timeline';
import { THINKSPACE_ROUTES } from '../thinkspace.routes';
import { ThinkspaceShellComponent } from './thinkspace-shell.component';

@Component({
  selector: 'badger-explorer',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: '<div class="mock-badger-explorer"></div>',
})
class MockBadgerExplorerComponent {
  preferredStore = input<string>('');
  initialPrefix = input<string>('');
  initialScopeFilter = input<string>('');
  showCloseButton = input<boolean>(true);
  closed = output<void>();
}

@Component({
  selector: 'feature-chat',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: '<div class="mock-routed-chat"></div>',
})
class MockChatContainerComponent {
  suppressBuiltinToc = input<boolean>(false);
  workbenchFileRequested = output<string>();
}

@Component({
  selector: 'feature-workbench',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: '<div class="mock-routed-workbench"></div>',
})
class MockWorkbenchViewerComponent {
  initialFilePath = input<string | null>(null);
  initialRef = input<string | null>(null);
  initialSourceRoot = input<string | null>(null);
  initialTab = input<string | null>(null);
  proposalMetadata = input<unknown>(null);
  reviewableCandidateIds = input<ReadonlyArray<string>>([]);
  reviewDecisionRequested = output<unknown>();
  startChatRequested = output<unknown>();
  backToChatRequested = output<void>();
}

describe('ThinkspaceShellComponent', () => {
  let component: ThinkspaceShellComponent;
  let fixture: ComponentFixture<ThinkspaceShellComponent>;

  const activeSpaceIdSig = signal<string | null>('epic-nodes');
  const activeChatIdSig = signal<string | null>('chat-1');
  const connectedSig = signal<boolean>(true);
  const strategiesCatalogSig = signal<SpaceStrategiesCatalog | null>(null);
  const isApplyingStrategySig = signal<boolean>(false);

  const loadChatsSpy = vi.fn().mockImplementation(
    async (spaceId: string, preferredChatId?: string | null) => {
      activeSpaceIdSig.set(spaceId);
      if (preferredChatId) {
        activeChatIdSig.set(preferredChatId);
      }
    }
  );
  const createSpaceSpy = vi.fn().mockImplementation(async (input, options) => {
    activeSpaceIdSig.set('early-med');
    const initialChat = options?.createInitialChat
      ? { id: 'chat-init', name: 'New Conversation', createdAt: '2026-12-18T10:00:00Z' }
      : null;
    activeChatIdSig.set(initialChat?.id ?? null);
    return {
      space: { id: 'early-med', name: input.name, isConfigured: true },
      initialChat,
    };
  });
  const createChatSpy = vi.fn().mockResolvedValue(null);
  const loadStrategiesSpy = vi.fn().mockResolvedValue(null);
  const applyStrategySpy = vi.fn().mockResolvedValue(null);
  const clearSessionSpy = vi.fn();
  const loadPreviousDigestsSpy = vi.fn().mockResolvedValue([]);
  const jumpToDigestSpy = vi.fn().mockResolvedValue(true);
  const setDigestPinSpy = vi.fn().mockResolvedValue(undefined);
  const updateDigestTagsSpy = vi.fn().mockResolvedValue(null);

  const buildProviders = () => [
    {
      provide: ThinkspaceStateService,
      useValue: {
        supportedThinkStates: signal(['concept', 'golang', 'typescript']),
        spaces: signal([
          { id: 'epic-nodes', name: 'Bronze Age Archives', isConfigured: true },
          { id: 'golang', name: 'Go Backend', isConfigured: true },
        ]),
        activeSpaceId: activeSpaceIdSig,
        chats: signal([
          { id: 'chat-1', name: 'Hurrian Hymn No. 6', createdAt: '2026-12-06T10:00:00Z' },
          { id: 'chat-2', name: 'Enheduanna Hymns', createdAt: '2026-12-07T10:00:00Z' },
        ]),
        activeChatId: activeChatIdSig,
        activeChatSourceRoot: signal('main'),
        activeThinkState: signal('concept'),
        spaceSettings: signal(DEFAULT_SPACE_SETTINGS),
        strategiesCatalog: strategiesCatalogSig,
        isApplyingStrategy: isApplyingStrategySig,
        supportsChallenge: signal(false),
        loadChats: loadChatsSpy,
        createSpace: createSpaceSpy,
        createChat: createChatSpy,
        loadSpaceSettings: vi.fn().mockResolvedValue(DEFAULT_SPACE_SETTINGS),
        updateSpaceSettings: vi.fn().mockResolvedValue(DEFAULT_SPACE_SETTINGS),
        loadStrategies: loadStrategiesSpy,
        applyStrategy: applyStrategySpy,
        loadShortcuts: vi.fn().mockResolvedValue([]),
      },
    },
    {
      provide: ChatConnectionService,
      useValue: {
        connected: connectedSig,
        clearSession: clearSessionSpy,
        submitReview: vi.fn(),
      },
    },
    {
      provide: ChatSessionCoordinator,
      useValue: {
        loadPreviousDigests: loadPreviousDigestsSpy,
        jumpToDigest: jumpToDigestSpy,
        setDigestPin: setDigestPinSpy,
        updateDigestTags: updateDigestTagsSpy,
      },
    },
    {
      provide: TimelineFacade,
      useValue: {
        viewMode: signal('linear'),
        fontScale: signal(100),
        isFocusMode: signal(false),
        isEditMode: signal(false),
        externalLeftDrawerOpen: signal(false),
        workbenchOpenRequest: signal(null),
        pinnedTocEntries: signal([]),
        hudRelevantTocEntries: signal([]),
        otherTocEntries: signal([]),
        hasMoreDigests: signal(false),
        isLoadingMoreDigests: signal(false),
        toggleFocusMode: vi.fn(),
        toggleEditMode: vi.fn(),
        toggleTocFollowHud: vi.fn(),
        toggleDigestExpanded: vi.fn(),
        toggleTagFilter: vi.fn(),
        uiSettings: {
          tagFilterMode: signal('visual'),
          tocFollowHud: signal(true),
        },
      },
    },
    {
      provide: WorkbenchService,
      useValue: {
        roots: signal([
          { id: 'main', name: 'Main', runtime: 'local', thinkStates: ['concept'] },
        ]),
        activeSourceRoot: signal('main'),
        effectiveRef: signal('main'),
        selectedFilePath: signal(null),
        fetchRoots: vi.fn().mockResolvedValue([]),
      },
    },
  ];

  const shellOverrideImports = [
    RouterOutlet,
    MockBadgerExplorerComponent,
    MockChatContainerComponent,
    MockWorkbenchViewerComponent,
    LeftDrawerComponent,
    ChatListPanelComponent,
    DigestTocDrawerComponent,
    ThinkspaceHeaderComponent,
    SpaceSettingsModalComponent,
  ];

  beforeEach(async () => {
    vi.clearAllMocks();
    activeSpaceIdSig.set('epic-nodes');
    activeChatIdSig.set('chat-1');
    connectedSig.set(true);
    strategiesCatalogSig.set(null);
    isApplyingStrategySig.set(false);

    await TestBed.configureTestingModule({
      imports: [ThinkspaceShellComponent],
      providers: buildProviders(),
    })
      .overrideComponent(ThinkspaceShellComponent, {
        set: { imports: shellOverrideImports },
      })
      .compileComponents();

    fixture = TestBed.createComponent(ThinkspaceShellComponent);
    component = fixture.componentInstance;
    fixture.detectChanges();
  });

  it('toggles the BadgerDB Graph Explorer overlay from the header button, seeds initialScopeFilter with activeSpaceId, and closes on Escape', () => {
    const host = fixture.nativeElement as HTMLElement;
    expect(fixture.debugElement.query(By.directive(MockBadgerExplorerComponent))).toBeNull();

    const badgerBtn = host.querySelector(
      'button[aria-label="Open Badger Explorer"]'
    ) as HTMLButtonElement;
    expect(badgerBtn).toBeTruthy();
    badgerBtn.click();
    fixture.detectChanges();

    const explorerDebug = fixture.debugElement.query(By.directive(MockBadgerExplorerComponent));
    expect(explorerDebug).toBeTruthy();
    expect(
      (explorerDebug.componentInstance as MockBadgerExplorerComponent).initialScopeFilter()
    ).toBe('epic-nodes');

    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    fixture.detectChanges();
    expect(component.isBadgerExplorerOpen()).toBe(false);
    expect(fixture.debugElement.query(By.directive(MockBadgerExplorerComponent))).toBeNull();
  });

  it('renders slim header with clickable ThinkSpace name, opens modal Space overlay, and avoids double clearSession when connected with an active chat', async () => {
    const host = fixture.nativeElement as HTMLElement;
    expect(host.textContent).toContain('Bronze Age Archives');
    expect(host.textContent).toContain('Hurrian Hymn No. 6');

    const spaceBtn = host.querySelector(
      'button[aria-label="Switch ThinkSpace"]'
    ) as HTMLButtonElement;
    spaceBtn.click();
    fixture.detectChanges();

    const dialog = host.querySelector('[role="dialog"][aria-modal="true"]');
    expect(dialog).toBeTruthy();

    const goOption = Array.from(host.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('Go Backend')
    ) as HTMLButtonElement;
    goOption.click();
    await fixture.whenStable();
    fixture.detectChanges();

    expect(loadChatsSpy).toHaveBeenCalledWith('golang');
    expect(clearSessionSpy).not.toHaveBeenCalled();
    expect(component.isSpacePickerOpen()).toBe(false);

    loadChatsSpy.mockImplementationOnce(async (spaceId: string) => {
      activeSpaceIdSig.set(spaceId);
      activeChatIdSig.set(null);
    });
    await component.selectSpace('epic-nodes');
    expect(clearSessionSpy).toHaveBeenCalledTimes(1);
  });

  it('loads strategies catalog when Space Settings opens and applies space-scoped strategy updates', async () => {
    const host = fixture.nativeElement as HTMLElement;
    strategiesCatalogSig.set({
      spaceStrategy: {
        taggingProfile: 'cohesive',
        digestProfile: 'continuous',
        cadence: 'on_action',
        autoStampEpoch: true,
        fastDepth: 2,
      },
      effectiveStrategy: {
        taggingProfile: 'cohesive',
        digestProfile: 'continuous',
        cadence: 'on_action',
        autoStampEpoch: true,
        fastDepth: 2,
      },
      presets: [
        {
          id: 'episodic_salon',
          label: 'Episodic Salon & Reviews',
          description: 'Clean work/subject epochs.',
          taggingProfile: 'episodic',
          digestProfile: 'episodic',
          cadence: 'on_turn',
          autoStampEpoch: false,
          fastDepth: 1,
        },
      ],
    });

    (host.querySelector('button[aria-label="Open Space Settings"]') as HTMLButtonElement).click();
    fixture.detectChanges();

    expect(loadStrategiesSpy).toHaveBeenCalledWith('epic-nodes', 'chat-1');
    const modalDebug = fixture.debugElement.query(By.directive(SpaceSettingsModalComponent));
    expect(modalDebug).toBeTruthy();

    (modalDebug.componentInstance as SpaceSettingsModalComponent).spaceStrategyApplied.emit({
      scope: 'space',
      presetId: 'episodic_salon',
    });
    await fixture.whenStable();
    fixture.detectChanges();

    expect(applyStrategySpy).toHaveBeenCalledWith({
      scope: 'space',
      presetId: 'episodic_salon',
    });
    expect(component.isSettingsOpen()).toBe(false);
  });

  it('supports + New ThinkSpace fast-path (Create & Start Chatting) and setup-path (Create & Organize Workbench)', async () => {
    const host = fixture.nativeElement as HTMLElement;

    (host.querySelector('button[aria-label="Switch ThinkSpace"]') as HTMLButtonElement).click();
    fixture.detectChanges();

    (host.querySelector('button[aria-label="New ThinkSpace"]') as HTMLButtonElement).click();
    fixture.detectChanges();

    const nameInput = host.querySelector(
      'input[aria-label="New ThinkSpace name"]'
    ) as HTMLInputElement;
    nameInput.value = 'Early Mediterranean';
    nameInput.dispatchEvent(new Event('input'));
    fixture.detectChanges();

    const organizeBtn = Array.from(host.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('Create & Organize Workbench')
    ) as HTMLButtonElement;
    organizeBtn.click();
    await fixture.whenStable();
    fixture.detectChanges();

    expect(createSpaceSpy).toHaveBeenCalledWith(
      { name: 'Early Mediterranean' },
      { createInitialChat: false }
    );
    expect(component.activeSurface()).toBe('workbench');
    const wbDebug = fixture.debugElement.query(By.directive(MockWorkbenchViewerComponent));
    expect((wbDebug.componentInstance as MockWorkbenchViewerComponent).initialTab()).toBe(
      'organize'
    );
  });

  it('projects independent ChatListPanel vs DigestTocDrawer inside LeftDrawer, wires TOC actions (including tagsUpdated) to ChatSessionCoordinator, and deep-links Desk files into Workbench', () => {
    const host = fixture.nativeElement as HTMLElement;

    const chatBreadcrumb = Array.from(host.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('Hurrian Hymn No. 6')
    ) as HTMLButtonElement;
    chatBreadcrumb.click();
    fixture.detectChanges();

    expect(component.activeDrawerPanel()).toBe('chats');
    const chatListDebug = fixture.debugElement.query(By.directive(ChatListPanelComponent));
    expect(chatListDebug).toBeTruthy();
    expect(fixture.debugElement.query(By.directive(DigestTocDrawerComponent))).toBeNull();

    (chatListDebug.componentInstance as ChatListPanelComponent).newConfiguredChatCreated.emit({
      name: 'Ugarit Trade',
      sourceRoot: 'ugarit',
      activeThinkState: 'concept',
    });
    expect(createChatSpy).toHaveBeenCalledWith({
      name: 'Ugarit Trade',
      sourceRoot: 'ugarit',
      activeThinkState: 'concept',
    });

    component.onDrawerTabSelected('toc');
    fixture.detectChanges();

    expect(component.activeDrawerPanel()).toBe('toc');
    const tocDebug = fixture.debugElement.query(By.directive(DigestTocDrawerComponent));
    expect(tocDebug).toBeTruthy();
    expect(fixture.debugElement.query(By.directive(ChatListPanelComponent))).toBeNull();

    const tocInst = tocDebug.componentInstance as DigestTocDrawerComponent;
    tocInst.jumpToDigestRequested.emit('d-1');
    expect(jumpToDigestSpy).toHaveBeenCalledWith('d-1');

    tocInst.pinChanged.emit({ digestId: 'd-1', pinContext: true });
    expect(setDigestPinSpy).toHaveBeenCalledWith('d-1', {
      pinUI: undefined,
      pinContext: true,
    });

    tocInst.tagsUpdated.emit({ digestId: 'd-1', tags: ['film', 'sinners'] });
    expect(updateDigestTagsSpy).toHaveBeenCalledWith('d-1', ['film', 'sinners'], true);

    tocInst.loadPreviousDigests.emit();
    expect(loadPreviousDigestsSpy).toHaveBeenCalledTimes(1);

    const chatDebug = fixture.debugElement.query(By.directive(MockChatContainerComponent));
    (chatDebug.componentInstance as MockChatContainerComponent).workbenchFileRequested.emit(
      'docs/hurrians/hurrian-hymn-6.md'
    );
    fixture.detectChanges();

    expect(component.activeSurface()).toBe('workbench');
    const wbDebug = fixture.debugElement.query(By.directive(MockWorkbenchViewerComponent));
    expect(wbDebug).toBeTruthy();
    expect((wbDebug.componentInstance as MockWorkbenchViewerComponent).initialFilePath()).toBe(
      'docs/hurrians/hurrian-hymn-6.md'
    );
  });

  it('restores workbench surface, spaceId, chatId, root, and deep-linked file on cold URL reload', async () => {
    TestBed.resetTestingModule();
    activeSpaceIdSig.set('golang');
    activeChatIdSig.set('chat-1');

    await TestBed.configureTestingModule({
      imports: [ThinkspaceShellComponent],
      providers: [provideRouter(THINKSPACE_ROUTES), ...buildProviders()],
    })
      .overrideComponent(ThinkspaceShellComponent, {
        set: { imports: shellOverrideImports },
      })
      .compileComponents();

    const router = TestBed.inject(Router);
    const routedFixture = TestBed.createComponent(ThinkspaceShellComponent);
    routedFixture.detectChanges();

    await router.navigateByUrl(
      '/epic-nodes/workbench?chat=chat-2&root=ugarit&file=docs/enheduanna/goddess-of-fearsome-power.md'
    );
    routedFixture.detectChanges();
    await routedFixture.whenStable();
    routedFixture.detectChanges();

    expect(loadChatsSpy).toHaveBeenCalledWith('epic-nodes', 'chat-2');
    expect(activeSpaceIdSig()).toBe('epic-nodes');
    expect(activeChatIdSig()).toBe('chat-2');
    expect(routedFixture.componentInstance.activeSurface()).toBe('workbench');

    const wbDebug = routedFixture.debugElement.query(By.directive(MockWorkbenchViewerComponent));
    expect(wbDebug).toBeTruthy();
    const wbInst = wbDebug.componentInstance as MockWorkbenchViewerComponent;
    expect(wbInst.initialSourceRoot()).toBe('ugarit');
    expect(wbInst.initialFilePath()).toBe(
      'docs/enheduanna/goddess-of-fearsome-power.md'
    );
  });

  it('defaults initialChatName to "thoughts" and forwards custom initial chat names on Create & Start Chatting', async () => {
    const host = fixture.nativeElement as HTMLElement;

    (host.querySelector('button[aria-label="Switch ThinkSpace"]') as HTMLButtonElement).click();
    fixture.detectChanges();
    (host.querySelector('button[aria-label="New ThinkSpace"]') as HTMLButtonElement).click();
    fixture.detectChanges();

    const nameInput = host.querySelector(
      'input[aria-label="New ThinkSpace name"]'
    ) as HTMLInputElement;
    nameInput.value = 'Bronze Age Notes';
    nameInput.dispatchEvent(new Event('input'));
    fixture.detectChanges();

    const startChatBtn = Array.from(host.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('Create & Start Chatting')
    ) as HTMLButtonElement;
    startChatBtn.click();
    await fixture.whenStable();
    fixture.detectChanges();

    expect(createSpaceSpy).toHaveBeenLastCalledWith(
      { name: 'Bronze Age Notes' },
      { createInitialChat: true, initialChatName: 'thoughts' }
    );

    // Now test with an explicit custom initial chat name
    (host.querySelector('button[aria-label="Switch ThinkSpace"]') as HTMLButtonElement).click();
    fixture.detectChanges();
    (host.querySelector('button[aria-label="New ThinkSpace"]') as HTMLButtonElement).click();
    fixture.detectChanges();

    const nameInput2 = host.querySelector(
      'input[aria-label="New ThinkSpace name"]'
    ) as HTMLInputElement;
    nameInput2.value = 'Sumerian Grammar';
    nameInput2.dispatchEvent(new Event('input'));

    const chatNameInput = host.querySelector(
      'input[aria-label="Initial chat name"]'
    ) as HTMLInputElement;
    chatNameInput.value = 'Ergative Verbs';
    chatNameInput.dispatchEvent(new Event('input'));
    fixture.detectChanges();

    const startChatBtn2 = Array.from(host.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('Create & Start Chatting')
    ) as HTMLButtonElement;
    startChatBtn2.click();
    await fixture.whenStable();
    fixture.detectChanges();

    expect(createSpaceSpy).toHaveBeenLastCalledWith(
      { name: 'Sumerian Grammar' },
      { createInitialChat: true, initialChatName: 'Ergative Verbs' }
    );
  });
});