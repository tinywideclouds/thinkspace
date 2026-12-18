export interface Point2D {
  x: number;
  y: number;
}

export interface RectBounds {
  x: number;
  y: number;
  width: number;
  height: number;
}

export interface ViewportTransform {
  zoom: number;
  panX: number;
  panY: number;
}

export function clampZoom(
  value: number,
  minZoom: number,
  maxZoom: number,
): number {
  if (!Number.isFinite(value)) return 1;
  return Math.max(minZoom, Math.min(maxZoom, value));
}

export function computeWheelZoomTransform(params: {
  current: ViewportTransform;
  deltaY: number;
  pointerX: number;
  pointerY: number;
  minZoom: number;
  maxZoom: number;
  sensitivity: number;
}): ViewportTransform {
  const { current, deltaY, pointerX, pointerY, minZoom, maxZoom, sensitivity } =
    params;
  const zoomDelta = -deltaY * sensitivity;
  const newZoom = clampZoom(
    current.zoom + current.zoom * zoomDelta,
    minZoom,
    maxZoom,
  );
  const scaleChange = newZoom - current.zoom;

  return {
    zoom: newZoom,
    panX:
      current.panX - ((pointerX - current.panX) / current.zoom) * scaleChange,
    panY:
      current.panY - ((pointerY - current.panY) / current.zoom) * scaleChange,
  };
}

export function computeBounds(rects: RectBounds[]): RectBounds | null {
  if (rects.length === 0) return null;

  let minX = Infinity;
  let minY = Infinity;
  let maxX = -Infinity;
  let maxY = -Infinity;

  for (const r of rects) {
    if (r.x < minX) minX = r.x;
    if (r.y < minY) minY = r.y;
    if (r.x + r.width > maxX) maxX = r.x + r.width;
    if (r.y + r.height > maxY) maxY = r.y + r.height;
  }

  return {
    x: minX,
    y: minY,
    width: Math.max(1, maxX - minX),
    height: Math.max(1, maxY - minY),
  };
}

export function computeFitBoundsTransform(params: {
  bounds: RectBounds;
  viewportWidth: number;
  viewportHeight: number;
  padding?: number;
  minZoom?: number;
  maxZoom?: number;
  maxFitZoom?: number;
}): ViewportTransform {
  const padding = params.padding ?? 48;
  const minZoom = params.minZoom ?? 0.1;
  const maxZoom = params.maxZoom ?? 3.0;
  const maxFitZoom = params.maxFitZoom ?? 1.0;

  const availW = Math.max(1, params.viewportWidth - padding * 2);
  const availH = Math.max(1, params.viewportHeight - padding * 2);
  const fitScale = Math.min(
    availW / params.bounds.width,
    availH / params.bounds.height,
  );
  const zoom = clampZoom(Math.min(maxFitZoom, fitScale), minZoom, maxZoom);

  const centerX = params.bounds.x + params.bounds.width / 2;
  const centerY = params.bounds.y + params.bounds.height / 2;

  return {
    zoom,
    panX: params.viewportWidth / 2 - centerX * zoom,
    panY: params.viewportHeight / 2 - centerY * zoom,
  };
}

export function computePanToCenterRect(params: {
  target: RectBounds;
  viewportWidth: number;
  viewportHeight: number;
  currentZoom: number;
}): Point2D {
  const centerX = params.target.x + params.target.width / 2;
  const centerY = params.target.y + params.target.height / 2;
  return {
    x: params.viewportWidth / 2 - centerX * params.currentZoom,
    y: params.viewportHeight / 2 - centerY * params.currentZoom,
  };
}

function isSameRect(a: RectBounds, b: RectBounds): boolean {
  return (
    a.x === b.x && a.y === b.y && a.width === b.width && a.height === b.height
  );
}

/**
 * Finds the closest node strictly before (`prev`: above in TB, left in LR) and strictly after
 * (`next`: below in TB, right in LR) `target` along the primary flow axis.
 */
export function findNeighborRects(
  target: RectBounds,
  candidates: ReadonlyArray<RectBounds>,
  orientation: 'TB' | 'LR' = 'TB',
): { prev: RectBounds | null; next: RectBounds | null } {
  const targetCenterX = target.x + target.width / 2;
  const targetCenterY = target.y + target.height / 2;

  let prev: RectBounds | null = null;
  let bestPrevScore = Infinity;

  let next: RectBounds | null = null;
  let bestNextScore = Infinity;

  for (const cand of candidates) {
    if (isSameRect(cand, target)) {
      continue;
    }

    if (orientation === 'LR') {
      const candRight = cand.x + cand.width;
      const candCenterY = cand.y + cand.height / 2;
      const crossDist = Math.abs(candCenterY - targetCenterY);

      if (candRight <= target.x + 1) {
        const rankGap = target.x - candRight;
        const score = rankGap * 1000 + crossDist * 0.1;
        if (score < bestPrevScore) {
          bestPrevScore = score;
          prev = cand;
        }
      } else if (cand.x >= target.x + target.width - 1) {
        const rankGap = cand.x - (target.x + target.width);
        const score = rankGap * 1000 + crossDist * 0.1;
        if (score < bestNextScore) {
          bestNextScore = score;
          next = cand;
        }
      }
    } else {
      const candBottom = cand.y + cand.height;
      const candCenterX = cand.x + cand.width / 2;
      const crossDist = Math.abs(candCenterX - targetCenterX);

      if (candBottom <= target.y + 1) {
        const rankGap = target.y - candBottom;
        const score = rankGap * 1000 + crossDist * 0.1;
        if (score < bestPrevScore) {
          bestPrevScore = score;
          prev = cand;
        }
      } else if (cand.y >= target.y + target.height - 1) {
        const rankGap = cand.y - (target.y + target.height);
        const score = rankGap * 1000 + crossDist * 0.1;
        if (score < bestNextScore) {
          bestNextScore = score;
          next = cand;
        }
      }
    }
  }

  return { prev, next };
}

/**
 * Backwards-compatible vertical neighbor helper (`TB` orientation).
 */
export function findVerticalNeighborRects(
  target: RectBounds,
  candidates: ReadonlyArray<RectBounds>,
): { above: RectBounds | null; below: RectBounds | null } {
  const { prev, next } = findNeighborRects(target, candidates, 'TB');
  return { above: prev, below: next };
}

/**
 * Computes a zoom + pan transform that locks `target` dead-center in the viewport while
 * framing at least `neighborPeekPx` of the adjacent `above`/`below` (TB) or `left`/`right` (LR) neighbors.
 */
export function computeNodeFocusZoomTransform(params: {
  target: RectBounds;
  above?: RectBounds | null;
  below?: RectBounds | null;
  left?: RectBounds | null;
  right?: RectBounds | null;
  viewportWidth: number;
  viewportHeight: number;
  neighborPeekPx?: number;
  padding?: number;
  minZoom?: number;
  maxZoom?: number;
  maxFocusZoom?: number;
}): ViewportTransform {
  const {
    target,
    above = null,
    below = null,
    left = null,
    right = null,
    viewportWidth,
    viewportHeight,
    neighborPeekPx = 38,
    padding = 28,
    minZoom = 0.1,
    maxZoom = 3.0,
    maxFocusZoom = 1.65,
  } = params;

  const centerX = target.x + target.width / 2;
  const centerY = target.y + target.height / 2;

  let halfSpanY = target.height / 2 + 44;
  if (above) {
    const aboveBottom = above.y + above.height;
    const desiredTopY = Math.max(above.y, aboveBottom - neighborPeekPx);
    halfSpanY = Math.max(halfSpanY, centerY - desiredTopY);
  }
  if (below) {
    const desiredBottomY = Math.min(
      below.y + below.height,
      below.y + neighborPeekPx,
    );
    halfSpanY = Math.max(halfSpanY, desiredBottomY - centerY);
  }

  let halfSpanX = target.width / 2 + 48;
  if (left) {
    const leftRight = left.x + left.width;
    const desiredLeftX = Math.max(left.x, leftRight - neighborPeekPx);
    halfSpanX = Math.max(halfSpanX, centerX - desiredLeftX);
  }
  if (right) {
    const desiredRightX = Math.min(
      right.x + right.width,
      right.x + neighborPeekPx,
    );
    halfSpanX = Math.max(halfSpanX, desiredRightX - centerX);
  }

  const availHalfH = Math.max(1, viewportHeight / 2 - padding);
  const availHalfW = Math.max(1, viewportWidth / 2 - padding);

  const rawZoom = Math.min(availHalfH / halfSpanY, availHalfW / halfSpanX);
  const effectiveCap = Math.min(maxZoom, maxFocusZoom);
  const zoom = clampZoom(Math.min(effectiveCap, rawZoom), minZoom, maxZoom);

  return {
    zoom,
    panX: viewportWidth / 2 - centerX * zoom,
    panY: viewportHeight / 2 - centerY * zoom,
  };
}