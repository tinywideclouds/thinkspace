import { DestroyRef, Signal, inject, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { ActivatedRoute, Router } from '@angular/router';

export interface QueryParamSignal<T> {
  (): T;
  readonly value: Signal<T>;
  set(value: T, options?: { replaceUrl?: boolean; syncUrl?: boolean }): void;
}

export function canNavigateWithRouter(router: Router | null): router is Router {
  if (!router) {
    return false;
  }
  if (Array.isArray(router.config)) {
    return router.config.length > 0;
  }
  return typeof router.navigate === 'function';
}

export function resolveActiveLeafRoute(
  router: Router,
  fallback: ActivatedRoute | null
): ActivatedRoute | undefined {
  let cur: ActivatedRoute | undefined = router.routerState?.root;
  while (cur?.firstChild) {
    cur = cur.firstChild;
  }
  return cur ?? fallback ?? undefined;
}

export function queryParamSignal<T extends string | null>(
  key: string,
  options: {
    defaultValue: T;
    parse?: (raw: string | null) => T;
    replaceUrl?: boolean;
    onExternalChange?: (next: T) => void;
  }
): QueryParamSignal<T> {
  const router = inject(Router, { optional: true });
  const route = inject(ActivatedRoute, { optional: true });
  const destroyRef = inject(DestroyRef);

  const parse =
    options.parse ??
    ((raw: string | null): T => {
      const trimmed = raw?.trim() || null;
      return (trimmed ?? options.defaultValue) as T;
    });

  const readCurrentRaw = (): string | null =>
    route?.snapshot?.queryParamMap?.get(key) ??
    router?.routerState?.snapshot?.root?.queryParamMap?.get(key) ??
    null;

  const inner = signal<T>(parse(readCurrentRaw()));

  if (route?.queryParamMap) {
    let skippedInitial = false;
    route.queryParamMap.pipe(takeUntilDestroyed(destroyRef)).subscribe((qMap) => {
      if (!skippedInitial) {
        skippedInitial = true;
        return;
      }
      const next = parse(qMap.get(key));
      if (next !== inner()) {
        inner.set(next);
        options.onExternalChange?.(next);
      }
    });
  }

  const accessor = (() => inner()) as QueryParamSignal<T>;
  Object.defineProperty(accessor, 'value', { get: () => inner.asReadonly() });

  accessor.set = (next: T, setOpts?: { replaceUrl?: boolean; syncUrl?: boolean }) => {
    inner.set(next);
    if (!canNavigateWithRouter(router) || setOpts?.syncUrl === false) {
      return;
    }
    const serialized = next && next !== options.defaultValue ? next : next || null;
    if ((readCurrentRaw() || null) === (serialized || null)) {
      return;
    }
    void router.navigate([], {
      relativeTo: resolveActiveLeafRoute(router, route),
      queryParams: { [key]: serialized },
      queryParamsHandling: 'merge',
      replaceUrl: setOpts?.replaceUrl ?? options.replaceUrl ?? false,
    });
  };

  return accessor;
}