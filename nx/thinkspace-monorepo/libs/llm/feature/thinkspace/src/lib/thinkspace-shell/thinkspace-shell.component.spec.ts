import { ComponentFixture, TestBed } from '@angular/core/testing';
import { Component, input, output, signal } from '@angular/core';
import { By } from '@angular/platform-browser';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import {
  ChatConnectionService,
  DEFAULT_SPACE_SETTINGS,
  ThinkspaceStateService,
  WorkbenchService,
} from '@org/llm-state-chat';
import { ChatListPanelComponent } from '@org/llm-ui-core';
import { DigestTocDrawerComponent, TimelineFacade } from '@org/llm-ui-timeline';
import { ChatContainerComponent } from '@org/llm-feature-chat';
import { WorkbenchViewerComponent } from '@org/llm-feature-workbench';
import { ThinkspaceShellComponent } from './thinkspace-shell.component';

@Component({ selector: 'llm-chat-container', standalone: true, template: '' })
class MockChatContainerComponent {
  showHeader = input<boolean>(true);
  suppressBuiltinToc = input<boolean>(false);
  workbenchFileRequested = output<string>();
}

@Component({ selector: 'feature-workbench', standalone: true, template: '' })
class MockWorkbenchViewerComponent {
  initialFilePath = input<string | null>(null);
  backToChatRequested = output<void>();
}

describe('ThinkspaceShellComponent', () => {
  let component: ThinkspaceShellComponent;
  let fixture: ComponentFixture<ThinkspaceShellComponent>;

  const loadChatsSpy = vi.fn();
  const clearSessionSpy = vi.fn();

  beforeEach(async () => {
    vi.clearAllMocks();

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
            activeSpaceId: signal('epic-nodes'),
            chats: signal([
              { id: 'chat-1', name: 'Hurrian Hymn No. 6', createdAt: '2026-12-06T10:00:00Z' },
            ]),
            activeChatId: signal('chat-1'),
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
            connected: signal(true),
            clearSession: clearSessionSpy,
            loadPreviousDigests: vi.fn(),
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
        remove: { imports: [ChatContainerComponent, WorkbenchViewerComponent] },
        add: { imports: [MockChatContainerComponent, MockWorkbenchViewerComponent] },
      })
      .compileComponents();

    fixture = TestBed.createComponent(ThinkspaceShellComponent);
    component = fixture.componentInstance;
    fixture.detectChanges();
  });

  it('renders slim header with clickable ThinkSpace name, opens Space overlay on click, and switches space', () => {
    const host = fixture.nativeElement as HTMLElement;
    expect(host.textContent).toContain('Bronze Age Archives');
    expect(host.textContent).toContain('Hurrian Hymn No. 6');

    const spaceBtn = host.querySelector(
      'button[aria-label="Switch ThinkSpace"]'
    ) as HTMLButtonElement;
    spaceBtn.click();
    fixture.detectChanges();

    const goOption = Array.from(host.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('Go Backend')
    ) as HTMLButtonElement;
    goOption.click();
    fixture.detectChanges();

    expect(loadChatsSpy).toHaveBeenCalledWith('golang');
    expect(clearSessionSpy).toHaveBeenCalled();
    expect(component.isSpacePickerOpen()).toBe(false);
  });

  it('projects independent ChatListPanel vs DigestTocDrawer inside LeftDrawer and deep-links Desk files into Workbench', () => {
    const host = fixture.nativeElement as HTMLElement;

    // 1. Clicking active chat breadcrumb mounts ChatListPanelComponent (NOT DigestTocDrawerComponent)
    const chatBreadcrumb = Array.from(host.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('Hurrian Hymn No. 6')
    ) as HTMLButtonElement;
    chatBreadcrumb.click();
    fixture.detectChanges();

    expect(component.activeDrawerPanel()).toBe('chats');
    expect(fixture.debugElement.query(By.directive(ChatListPanelComponent))).toBeTruthy();
    expect(fixture.debugElement.query(By.directive(DigestTocDrawerComponent))).toBeNull();

    // 2. Switching to 'toc' mounts DigestTocDrawerComponent (NOT ChatListPanelComponent)
    component.onDrawerTabSelected('toc');
    fixture.detectChanges();

    expect(component.activeDrawerPanel()).toBe('toc');
    expect(fixture.debugElement.query(By.directive(DigestTocDrawerComponent))).toBeTruthy();
    expect(fixture.debugElement.query(By.directive(ChatListPanelComponent))).toBeNull();

    // 3. Deep-link from Chat Desk opens WorkbenchViewerComponent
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