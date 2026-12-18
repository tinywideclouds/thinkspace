import { DestroyRef, Injectable, effect, inject, signal, untracked } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { NavigationEnd, Router } from '@angular/router';
import { filter } from 'rxjs/operators';
import { DEFAULT_SOURCE_ROOT_ID, normalizeSourceRootId } from '@org/llm-domain-workbench';
import { ThinkspaceStateService } from '@org/llm-state-thinkspace';
import { WorkbenchService } from '@org/llm-state-workbench';
import { ThinkspaceSurfaceMode } from '@org/llm-ui-thinkspace';
import { WorkbenchSidebarTab } from '@org/llm-ui-workbench';

@Injectable()
export class ThinkspaceUrlCoordinator {
  private destroyRef = inject(DestroyRef);
  private router = inject(Router, { optional: true });
  private workspace = inject(ThinkspaceStateService);
  private workbench = inject(WorkbenchService);

  public readonly isRouted = Boolean(
    this.router &&
      Array.isArray(this.router.config) &&
      this.router.config.length > 0
  );

  public activeSurface = signal<ThinkspaceSurfaceMode>('chat');
  public deepLinkedFilePath = signal<string | null>(null);
  public deepLinkedRef = signal<string | null>(null);
  public deepLinkedSourceRoot = signal<string | null>(null);
  public deepLinkedWorkbenchTab = signal<WorkbenchSidebarTab | null>(null);

  private initialNavigationSettled = signal<boolean>(false);

  constructor() {
    if (!this.isRouted || !this.router) {
      return;
    }

    if (this.router.navigated) {
      this.initialNavigationSettled.set(true);
      this.syncFromRouterState();
    }

    this.router.events
      .pipe(
        filter((ev): ev is NavigationEnd => ev instanceof NavigationEnd),
        takeUntilDestroyed(this.destroyRef)
      )
      .subscribe(() => {
        this.initialNavigationSettled.set(true);
        this.syncFromRouterState();
      });

    effect(() => {
      if (!this.initialNavigationSettled()) {
        return;
      }
      const spaceId = this.workspace.activeSpaceId();
      const chatId = this.workspace.activeChatId();
      if (!spaceId) {
        return;
      }
      untracked(() => {
        const activeRouteSnap = this.router?.routerState.snapshot.root.firstChild;
        const routeSpace = activeRouteSnap?.paramMap.get('spaceId')?.trim() || null;
        if (!routeSpace) {
          this.navigateToChat(spaceId, chatId, true);
        }
      });
    });
  }

  private canNavigate(router: Router | null): router is Router {
    return Boolean(
      this.isRouted &&
        router &&
        Array.isArray(router.config) &&
        router.config.length > 0
    );
  }

  private syncFromRouterState(): void {
    if (!this.router) {
      return;
    }
    const rootSnap = this.router.routerState.snapshot.root;
    const childSnap = rootSnap.firstChild;
    if (!childSnap) {
      return;
    }

    const surface =
      (childSnap.data?.['surface'] as ThinkspaceSurfaceMode | undefined) ?? 'chat';
    this.activeSurface.set(surface);

    const spaceId = childSnap.paramMap.get('spaceId')?.trim() || null;
    const chatId =
      childSnap.paramMap.get('chatId')?.trim() ||
      rootSnap.queryParamMap.get('chat')?.trim() ||
      childSnap.queryParamMap.get('chat')?.trim() ||
      null;

    if (surface === 'workbench') {
      const urlFile = rootSnap.queryParamMap.get('file')?.trim() || null;
      const urlRef = rootSnap.queryParamMap.get('ref')?.trim() || null;
      const urlRoot = rootSnap.queryParamMap.get('root')?.trim() || null;
      const rawTab = rootSnap.queryParamMap.get('tab')?.trim() || null;
      const urlTab: WorkbenchSidebarTab | null =
        rawTab === 'files' ||
        rawTab === 'history' ||
        rawTab === 'open' ||
        rawTab === 'organize'
          ? rawTab
          : null;
      this.deepLinkedFilePath.set(urlFile);
      this.deepLinkedRef.set(urlRef);
      this.deepLinkedSourceRoot.set(urlRoot);
      this.deepLinkedWorkbenchTab.set(urlTab);
    }

    console.info(
      `[ThinkspaceUrl] Synced route -> surface=${surface} space=${spaceId ?? '(default)'} chat=${chatId ?? '(default)'}`
    );

    if (!spaceId) {
      return;
    }

    if (this.workspace.activeSpaceId() !== spaceId) {
      void this.workspace.loadChats(spaceId, chatId);
    } else if (chatId && this.workspace.activeChatId() !== chatId) {
      this.workspace.activeChatId.set(chatId);
    }
  }

  public navigateToSurface(mode: ThinkspaceSurfaceMode): void {
    if (this.activeSurface() === mode) {
      return;
    }
    this.activeSurface.set(mode);

    const spaceId = this.workspace.activeSpaceId();
    if (!spaceId || !this.canNavigate(this.router)) {
      return;
    }

    if (mode === 'workbench') {
      this.openFileInWorkbench(
        this.workbench.selectedFilePath?.() ?? this.deepLinkedFilePath(),
        this.workbench.effectiveRef?.() ?? this.deepLinkedRef() ?? 'main',
        this.workbench.activeSourceRoot?.() ?? this.deepLinkedSourceRoot()
      );
    } else {
      this.navigateToChat(spaceId, this.workspace.activeChatId(), false);
    }
  }

  public navigateToSpace(spaceId: string, chatId: string | null): void {
    this.deepLinkedFilePath.set(null);
    this.deepLinkedRef.set(null);
    this.deepLinkedSourceRoot.set(null);
    this.deepLinkedWorkbenchTab.set(null);
    const router = this.router;
    if (!this.canNavigate(router) || !spaceId) {
      return;
    }
    if (this.activeSurface() === 'workbench') {
      void router.navigate([spaceId, 'workbench'], {
        queryParams: { chat: chatId || null },
      });
    } else {
      this.navigateToChat(spaceId, chatId, false);
    }
  }

  public navigateToChat(
    spaceId: string,
    chatId: string | null,
    replaceUrl = false
  ): void {
    this.deepLinkedWorkbenchTab.set(null);
    this.activeSurface.set('chat');
    const router = this.router;
    if (!this.canNavigate(router) || !spaceId) {
      return;
    }
    const commands = chatId ? [spaceId, 'chat', chatId] : [spaceId, 'chat'];
    void router.navigate(commands, { replaceUrl });
  }

  public openWorkbenchOrganizer(spaceId?: string): void {
    const targetSpace = spaceId || this.workspace.activeSpaceId();
    this.deepLinkedFilePath.set(null);
    this.deepLinkedRef.set('main');
    this.deepLinkedWorkbenchTab.set('organize');
    this.activeSurface.set('workbench');

    const router = this.router;
    if (!this.canNavigate(router) || !targetSpace) {
      return;
    }

    void router.navigate([targetSpace, 'workbench'], {
      queryParams: {
        chat: this.workspace.activeChatId() || null,
        tab: 'organize',
      },
    });
  }

  public openFileInWorkbench(
    path: string | null,
    ref: string | null = null,
    sourceRoot: string | null = null
  ): void {
    const normRoot = sourceRoot ? normalizeSourceRootId(sourceRoot) : null;
    this.deepLinkedRef.set(ref);
    this.deepLinkedFilePath.set(path);
    this.deepLinkedSourceRoot.set(normRoot);
    this.deepLinkedWorkbenchTab.set(null);
    this.activeSurface.set('workbench');

    const spaceId = this.workspace.activeSpaceId();
    const router = this.router;
    if (!this.canNavigate(router) || !spaceId) {
      return;
    }

    const effectiveRef = ref || this.workbench.effectiveRef?.() || 'main';
    const tab = effectiveRef.startsWith('proposal-')
      ? 'history'
      : effectiveRef.startsWith('candidate/')
        ? 'open'
        : 'files';

    void router.navigate([spaceId, 'workbench'], {
      queryParams: {
        chat: this.workspace.activeChatId() || null,
        tab,
        ...(normRoot && normRoot !== DEFAULT_SOURCE_ROOT_ID ? { root: normRoot } : {}),
        ref: effectiveRef,
        file: path || null,
      },
    });
  }
}