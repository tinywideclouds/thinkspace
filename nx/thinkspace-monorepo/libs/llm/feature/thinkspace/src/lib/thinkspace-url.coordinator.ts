import { DestroyRef, Injectable, effect, inject, signal, untracked } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { NavigationEnd, Router } from '@angular/router';
import { filter } from 'rxjs/operators';
import { ThinkspaceStateService } from '@org/llm-state-thinkspace';
import { WorkbenchService } from '@org/llm-state-workbench';
import { ThinkspaceSurfaceMode } from '@org/llm-ui-thinkspace';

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

  private canNavigate(): boolean {
    return Boolean(
      this.isRouted &&
        this.router &&
        Array.isArray(this.router.config) &&
        this.router.config.length > 0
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
      this.deepLinkedFilePath.set(urlFile);
      this.deepLinkedRef.set(urlRef);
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
    if (!spaceId || !this.canNavigate()) {
      return;
    }

    if (mode === 'workbench') {
      this.openFileInWorkbench(
        this.workbench.selectedFilePath?.() ?? this.deepLinkedFilePath(),
        this.workbench.effectiveRef?.() ?? this.deepLinkedRef() ?? 'main'
      );
    } else {
      this.navigateToChat(spaceId, this.workspace.activeChatId(), false);
    }
  }

  public navigateToSpace(spaceId: string, chatId: string | null): void {
    this.deepLinkedFilePath.set(null);
    this.deepLinkedRef.set(null);
    if (!this.canNavigate() || !spaceId) {
      return;
    }
    if (this.activeSurface() === 'workbench') {
      void this.router!.navigate([spaceId, 'workbench'], {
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
    this.activeSurface.set('chat');
    if (!this.canNavigate() || !spaceId) {
      return;
    }
    const commands = chatId ? [spaceId, 'chat', chatId] : [spaceId, 'chat'];
    void this.router!.navigate(commands, { replaceUrl });
  }

  public openFileInWorkbench(path: string | null, ref: string | null = null): void {
    this.deepLinkedRef.set(ref);
    this.deepLinkedFilePath.set(path);
    this.activeSurface.set('workbench');

    const spaceId = this.workspace.activeSpaceId();
    if (!this.canNavigate() || !spaceId) {
      return;
    }

    const effectiveRef = ref || this.workbench.effectiveRef?.() || 'main';
    const tab = effectiveRef.startsWith('proposal-')
      ? 'history'
      : effectiveRef.startsWith('candidate/')
        ? 'open'
        : 'files';

    void this.router!.navigate([spaceId, 'workbench'], {
      queryParams: {
        chat: this.workspace.activeChatId() || null,
        tab,
        ref: effectiveRef,
        file: path || null,
      },
    });
  }
}