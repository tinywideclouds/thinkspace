import { describe, it, expect } from 'vitest';
import { computePackedDagLayout } from './packed-dag-layout';

describe('computePackedDagLayout', () => {
  it('separates weakly connected subgraphs and wraps isolated singletons into a compact 2D grid', () => {
    const packed = computePackedDagLayout(
      [
        { id: 'c1', data: 'c1', laneKey: 'events:a' },
        { id: 'c2', parentIds: ['c1'], data: 'c2', laneKey: 'events:a' },
        { id: 'd1', data: 'd1', laneKey: 'events:b' },
        { id: 'd2', parentIds: ['d1'], data: 'd2', laneKey: 'events:b' },
        { id: 's1', data: 's1', laneKey: 'ctx' },
        { id: 's2', data: 's2', laneKey: 'ctx' },
        { id: 's3', data: 's3', laneKey: 'ctx' },
        { id: 's4', data: 's4', laneKey: 'ctx' },
        { id: 's5', data: 's5', laneKey: 'ctx' },
        { id: 's6', data: 's6', laneKey: 'ctx' },
      ],
      { orientation: 'TB', nodeWidth: 260, nodeHeight: 110, singletonCols: 2 },
    );

    expect(packed.nodes).toHaveLength(10);
    expect(packed.edges).toHaveLength(2);

    const c1 = packed.nodes.find((n) => n.id === 'c1')!;
    const c2 = packed.nodes.find((n) => n.id === 'c2')!;
    expect(c2.y).toBeGreaterThan(c1.y);

    const singletonYs = new Set(
      packed.nodes.filter((n) => n.id.startsWith('s')).map((n) => n.y),
    );
    expect(singletonYs.size).toBeGreaterThan(1);
  });

  it('routes LR connectors cleanly when shifted across multiple component blocks', () => {
    const packed = computePackedDagLayout(
      [
        { id: 'a1', data: 'a1' },
        { id: 'a2', parentIds: ['a1'], data: 'a2' },
        { id: 'b1', data: 'b1' },
        { id: 'b2', parentIds: ['b1'], data: 'b2' },
      ],
      { orientation: 'LR', nodeWidth: 240, nodeHeight: 100 },
    );

    expect(packed.edges).toHaveLength(2);
    const b1 = packed.nodes.find((n) => n.id === 'b1')!;
    const bEdge = packed.edges.find((e) => e.sourceId === 'b1')!;
    expect(bEdge.pathData).toContain(`M ${b1.x + b1.width} ${b1.y + b1.height / 2}`);
  });
});