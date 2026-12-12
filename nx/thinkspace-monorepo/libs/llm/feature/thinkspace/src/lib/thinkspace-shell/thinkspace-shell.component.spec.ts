import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ChangeDetectionStrategy, Component, input, output, signal } from '@angular/core';
import { By } from '@angular/platform-browser';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { DEFAULT_SPACE_SETTINGS } from '@org/llm-domain-thinkspace';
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
import { ThinkspaceShellComponent } from './thinkspace-shell.component';

@Component({
  selector: 'feature-chat',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: '',
})
class MockChatContainerComponent {
  suppressBuiltinToc = input<boolean>(false);
  workbenchFileRequested = output<string>();
}

@Component({
  selector: 'feature-workbench',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: '',
})
class MockWorkbenchViewerComponent {
  initialFilePath = input<string | null>(null);
  initialRef = input<string | null>(null);
  proposalMetadata = input<unknown>(null);
  reviewableCandidateIds = input<ReadonlyArray<string>>([]);
  reviewDecisionRequested = output<unknown>();
  backToChatRequested = output<void>();
}

describe('ThinkspaceShellComponent', () => {
  let component: ThinkspaceShellComponent;
  let fixture: ComponentFixture<ThinkspaceShellComponent>;

  const activeSpaceIdSig = signal<string | null>('epic-nodes');
  const activeChatIdSig = signal<string | null>('chat-1');
  const connectedSig = signal<boolean>(true);
  const loadChatsSpy = vi.fn().mockImplementation(async (spaceId: string) => {
    activeSpaceIdSig.set(spaceId);
  });
  const clearSessionSpy = vi.fn();
  const loadPreviousDigestsSpy = vi.fn().mockResolvedValue([]);
  const jumpToDigestSpy = vi.fn().mockResolvedValue(true);
  const setDigestPinSpy = vi.fn().mockResolvedValue(undefined);

  beforeEach(async () => {
    vi.clearAllMocks();
    activeSpaceIdSig.set('epic-nodes');
    activeChatIdSig.set('chat-1');
    connectedSig.set(true);

    await TestBed.configureTestingModule({
      imports: [ThinkspaceShellComponent],
      providers: [
        {
          provide: ThinkspaceStateService,
          useValue: {
            spaces: signal([
              { id: 'epic-nodes', name: 'Bronze Age Archives', isConfigured: true },
              { id: 'golang', name: 'Go Backend', isConfigured: true },
            ]),
            activeSpaceId: activeSpaceIdSig,
            chats: signal([
              { id: 'chat-1', name: 'Hurrian Hymn No. 6', createdAt: '2026-12-06T10:00:00Z' },
            ]),
            activeChatId: activeChatIdSig,
            spaceSettings: signal(DEFAULT_SPACE_SETTINGS),
            supportsChallenge: signal(false),
            loadChats: loadChatsSpy,
            createChat: vi.fn().mockResolvedValue(undefined),
            loadSpaceSettings: vi.fn().mockResolvedValue(DEFAULT_SPACE_SETTINGS),
            updateSpaceSettings: vi.fn().mockResolvedValue(DEFAULT_SPACE_SETTINGS),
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
            effectiveRef: signal('main'),
          },
        },
      ],
    })
      .overrideComponent(ThinkspaceShellComponent, {
        set: {
          imports: [
            MockChatContainerComponent,
            MockWorkbenchViewerComponent,
            LeftDrawerComponent,
            ChatListPanelComponent,
            DigestTocDrawerComponent,
            ThinkspaceHeaderComponent,
            SpaceSettingsModalComponent,
          ],
        },
      })
      .compileComponents();

    fixture = TestBed.createComponent(ThinkspaceShellComponent);
    component = fixture.componentInstance;
    fixture.detectChanges();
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

  it('projects independent ChatListPanel vs DigestTocDrawer inside LeftDrawer, wires TOC actions to ChatSessionCoordinator, and deep-links Desk files into Workbench', () => {
    const host = fixture.nativeElement as HTMLElement;

    const chatBreadcrumb = Array.from(host.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('Hurrian Hymn No. 6')
    ) as HTMLButtonElement;
    chatBreadcrumb.click();
    fixture.detectChanges();

    expect(component.activeDrawerPanel()).toBe('chats');
    expect(fixture.debugElement.query(By.directive(ChatListPanelComponent))).toBeTruthy();
    expect(fixture.debugElement.query(By.directive(DigestTocDrawerComponent))).toBeNull();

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
});