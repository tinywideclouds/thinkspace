import { Point2D, RectBounds } from './graph.math';

export type EdgeOrientation = 'TB' | 'LR';

export function portForRect(
  rect: RectBounds,
  side: 'top' | 'bottom' | 'left' | 'right',
): Point2D {
  switch (side) {
    case 'top':
      return { x: rect.x + rect.width / 2, y: rect.y };
    case 'bottom':
      return { x: rect.x + rect.width / 2, y: rect.y + rect.height };
    case 'left':
      return { x: rect.x, y: rect.y + rect.height / 2 };
    case 'right':
      return { x: rect.x + rect.width, y: rect.y + rect.height / 2 };
  }
}

export function buildCubicBezierPath(
  start: Point2D,
  end: Point2D,
  orientation: EdgeOrientation = 'TB',
): string {
  if (orientation === 'LR') {
    const controlX = start.x + (end.x - start.x) / 2;
    return `M ${start.x} ${start.y} C ${controlX} ${start.y}, ${controlX} ${end.y}, ${end.x} ${end.y}`;
  }
  const controlY = start.y + (end.y - start.y) / 2;
  return `M ${start.x} ${start.y} C ${start.x} ${controlY}, ${end.x} ${controlY}, ${end.x} ${end.y}`;
}

export function buildConnectorPath(
  source: RectBounds,
  target: RectBounds,
  orientation: EdgeOrientation = 'TB',
): string {
  if (orientation === 'LR') {
    return buildCubicBezierPath(
      portForRect(source, 'right'),
      portForRect(target, 'left'),
      'LR',
    );
  }
  return buildCubicBezierPath(
    portForRect(source, 'bottom'),
    portForRect(target, 'top'),
    'TB',
  );
}
