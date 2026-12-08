import { describe, it, expect } from 'vitest';
import {
  computeBounds,
  computeFitBoundsTransform,
  computeNodeFocusZoomTransform,
  computePanToCenterRect,
  computeWheelZoomTransform,
  findVerticalNeighborRects,
} from './graph.math';
import { buildConnectorPath } from './edge-routing';
import { computeLayeredDagLayout } from './dag-layout';
import { scheduleKahnWaves } from './kahn-graph';

describe('graph math, edge routing, dag layout, and kahn waves', () => {
  it('computes pointer-anchored wheel zoom, bounds, fitBounds, and pan-to-center', () => {
    const zoomed = computeWheelZoomTransform({
      current: { zoom: 1, panX: 0, panY: 0 },
      deltaY: -100,
      pointerX: 500,
      pointerY: 500,
      minZoom: 0.1,
      maxZoom: 3,
      sensitivity: 0.002,
    });
    expect(zoomed.zoom).toBeGreaterThan(1);
    expect(zoomed.panX).toBeLessThan(0);
    expect(zoomed.panY).toBeLessThan(0);

    const bounds = computeBounds([
      { x: 0, y: 0, width: 200, height: 100 },
      { x: 300, y: 200, width: 200, height: 100 },
    ]);
    expect(bounds).toEqual({ x: 0, y: 0, width: 500, height: 300 });

    const fitted = computeFitBoundsTransform({
      bounds: bounds!,
      viewportWidth: 1000,
      viewportHeight: 600,
      padding: 50,
    });
    expect(fitted.zoom).toBeLessThanOrEqual(1);

    const panned = computePanToCenterRect({
      target: { x: 100, y: 200, width: 280, height: 116 },
      viewportWidth: 800,
      viewportHeight: 600,
      currentZoom: 1,
    });
    expect(panned).toEqual({ x: 800 / 2 - 240, y: 600 / 2 - 258 });
  });

  it('centers double-clicked target node while keeping bottom of node above and top of node below visible', () => {
    const parentRect = { x: 100, y: 0, width: 280, height: 116 };
    const targetRect = { x: 100, y: 196, width: 280, height: 116 };
    const childRect = { x: 100, y: 392, width: 280, height: 116 };

    const neighbors = findVerticalNeighborRects(targetRect, [
      parentRect,
      targetRect,
      childRect,
    ]);
    expect(neighbors.above).toEqual(parentRect);
    expect(neighbors.below).toEqual(childRect);

    const viewportW = 900;
    const viewportH = 600;
    const tf = computeNodeFocusZoomTransform({
      target: targetRect,
      above: neighbors.above,
      below: neighbors.below,
      viewportWidth: viewportW,
      viewportHeight: viewportH,
      neighborPeekPx: 36,
      padding: 24,
    });

    // Target center (240, 254) must map to exact viewport center (450, 300)
    const screenCenterX = (targetRect.x + targetRect.width / 2) * tf.zoom + tf.panX;
    const screenCenterY = (targetRect.y + targetRect.height / 2) * tf.zoom + tf.panY;
    expect(screenCenterX).toBeCloseTo(viewportW / 2, 4);
    expect(screenCenterY).toBeCloseTo(viewportH / 2, 4);

    // Bottom of parent above (y = 116) must be inside top of viewport (> 0)
    const parentBottomScreenY = (parentRect.y + parentRect.height) * tf.zoom + tf.panY;
    expect(parentBottomScreenY).toBeGreaterThan(24);

    // Top of child below (y = 392) must be inside bottom of viewport (< 600)
    const childTopScreenY = childRect.y * tf.zoom + tf.panY;
    expect(childTopScreenY).toBeLessThan(viewportH - 24);
  });

  it('routes LR and TB connector paths and lays out layered DAGs in both orientations', () => {
    const lrPath = buildConnectorPath(
      { x: 0, y: 0, width: 200, height: 100 },
      { x: 260, y: 120, width: 200, height: 100 },
      'LR',
    );
    expect(lrPath).toContain('M 200 50 C 230 50');

    const tbLayout = computeLayeredDagLayout(
      [
        { id: 'root', data: 'root' },
        { id: 'a', parentIds: ['root'], data: 'a' },
        { id: 'b', parentIds: ['root'], data: 'b' },
        { id: 'join', parentIds: ['a', 'b'], data: 'join' },
      ],
      {
        orientation: 'TB',
        nodeWidth: 280,
        nodeHeight: 116,
        gapX: 50,
        gapY: 80,
      },
    );
    expect(tbLayout.nodes).toHaveLength(4);
    expect(tbLayout.edges).toHaveLength(4);

    const lrLayout = computeLayeredDagLayout(
      [
        { id: 'w1', data: 'w1' },
        { id: 'w2', parentIds: ['w1'], data: 'w2' },
      ],
      {
        orientation: 'LR',
        nodeWidth: 260,
        nodeHeight: 110,
        gapX: 60,
        gapY: 32,
      },
    );
    const n1 = lrLayout.nodes.find((n) => n.id === 'w1')!;
    const n2 = lrLayout.nodes.find((n) => n.id === 'w2')!;
    expect(n2.x).toBeGreaterThan(n1.x);
  });

  it('schedules Kahn waves with competitive isolation, file-overlap deferral, and conflict detection', () => {
    const res = scheduleKahnWaves([
      { id: 'wp-1', targetFiles: ['a.go'], agentCount: 1 },
      { id: 'wp-2', targetFiles: ['a.go'], agentCount: 1 },
      { id: 'wp-3', targetFiles: ['b.go'], agentCount: 1 },
      {
        id: 'wp-4',
        dependsOn: ['wp-1', 'wp-3'],
        targetFiles: ['c.go'],
        agentCount: 2,
      },
    ]);

    expect(res.hasCycle).toBe(false);
    expect(res.waves[0].nodes.map((n) => n.id)).toEqual(['wp-1', 'wp-3']);
    expect(res.waves[1].nodes.map((n) => n.id)).toEqual(['wp-2']);
    expect(res.waves[2].isCompetitive).toBe(true);
    expect(res.waves[2].nodes.map((n) => n.id)).toEqual(['wp-4']);
  });
});