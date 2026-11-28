import { describe, it, expect } from 'vitest';
import { EpicGraphPlan } from '@org/llm-core-facade';
import {
  buildEpicWaveLayout,
  cloneEpicPlan,
  updateWorkPackageInPlan,
} from './epic-graph.models';

describe('epic-graph.models (Kahn Wave Layout & Live Plan Re-Packing)', () => {
  const samplePlan: EpicGraphPlan = {
    goal: 'Stage 1-3 Refactor',
    invariants: 'Disjoint files per wave',
    packages: [
      {
        id: 'wp-role-specs',
        title: 'Role Specs',
        instruction: 'Add ModelSpec',
        dependsOn: [],
        targetFiles: ['internal/thinkstate/config.go'],
        agentCount: 1,
        requireGate: true,
        status: 'pending',
        attempt: 0,
      },
      {
        id: 'wp-yaml',
        title: 'YAML Registry',
        instruction: 'Parse models.yaml',
        dependsOn: ['wp-role-specs'],
        targetFiles: ['internal/config/parser.go'],
        agentCount: 1,
        requireGate: false,
        status: 'pending',
        attempt: 0,
      },
      {
        id: 'wp-gemini',
        title: 'Gemini Adapter',
        instruction: 'Map thinking levels',
        dependsOn: ['wp-role-specs'],
        targetFiles: ['internal/llm/gemini/adapter.go'],
        agentCount: 1,
        requireGate: false,
        status: 'pending',
        attempt: 0,
      },
      {
        id: 'wp-assembler',
        title: 'Candidate Assembler',
        instruction: 'Zero-token adopt_files',
        dependsOn: ['wp-yaml', 'wp-gemini'],
        targetFiles: ['internal/session/turn/candidate_assembler.go'],
        agentCount: 2,
        requireGate: false,
        status: 'pending',
        attempt: 0,
      },
      {
        id: 'wp-tool',
        title: 'Adjudicate Tool',
        instruction: 'Add adjudicate_wave',
        dependsOn: ['wp-yaml', 'wp-gemini'],
        targetFiles: ['internal/session/tools/adjudicate_wave.go'],
        agentCount: 1,
        requireGate: false,
        status: 'pending',
        attempt: 0,
      },
    ],
  };

  it('isolates competitive (agentCount > 1) packages into their own wave and merges them when tuned down to 1', () => {
    const initialLayout = buildEpicWaveLayout(samplePlan);
    expect(initialLayout.hasCycle).toBe(false);
    // Wave 0: [wp-role-specs], Wave 1: [wp-yaml, wp-gemini], Wave 2: [wp-assembler (2 agents)], Wave 3: [wp-tool]
    expect(initialLayout.lanes).toHaveLength(4);
    expect(initialLayout.lanes[0].badge).toBe('GATE');
    expect(initialLayout.lanes[1].badge).toBe('2 PARALLEL');
    expect(initialLayout.lanes[2].badge).toBe('2 AGENTS');

    // Tune wp-assembler down to 1 agent -> wp-assembler and wp-tool pack into Wave 2 together!
    const tuned = updateWorkPackageInPlan(cloneEpicPlan(samplePlan), {
      ...samplePlan.packages[3],
      agentCount: 1,
    });
    const repackedLayout = buildEpicWaveLayout(tuned);
    expect(repackedLayout.lanes).toHaveLength(3);
    expect(repackedLayout.lanes[2].badge).toBe('2 PARALLEL');
  });

  it('flags independent file overlaps and serializes colliding packages across waves', () => {
    const collidingPlan = updateWorkPackageInPlan(cloneEpicPlan(samplePlan), {
      ...samplePlan.packages[2],
      targetFiles: ['internal/config/parser.go'], // Collides with wp-yaml!
    });

    const layout = buildEpicWaveLayout(collidingPlan);
    expect(layout.fileOverlaps).toEqual([
      {
        file: 'internal/config/parser.go',
        packageIds: ['wp-yaml', 'wp-gemini'],
      },
    ]);

    const yamlNode = layout.nodes.find((n) => n.id === 'wp-yaml')!;
    const geminiNode = layout.nodes.find((n) => n.id === 'wp-gemini')!;
    expect(yamlNode.waveIndex).not.toBe(geminiNode.waveIndex);
  });

  it('detects dependency cycles without crashing and places cyclic nodes in an Unscheduled column', () => {
    const cyclic: EpicGraphPlan = {
      goal: 'Broken cycle',
      invariants: '',
      packages: [
        {
          id: 'wp-a',
          title: 'A',
          instruction: 'Do A',
          dependsOn: ['wp-b'],
          targetFiles: ['a.go'],
          agentCount: 1,
          requireGate: false,
          status: 'pending',
          attempt: 0,
        },
        {
          id: 'wp-b',
          title: 'B',
          instruction: 'Do B',
          dependsOn: ['wp-a'],
          targetFiles: ['b.go'],
          agentCount: 1,
          requireGate: false,
          status: 'pending',
          attempt: 0,
        },
      ],
    };

    const layout = buildEpicWaveLayout(cyclic);
    expect(layout.hasCycle).toBe(true);
    expect(layout.unscheduledPackageIds).toEqual(['wp-a', 'wp-b']);
    expect(layout.lanes[0].badge).toBe('CYCLE');
  });
});