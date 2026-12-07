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
