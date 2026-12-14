import { describe, it, expect } from 'vitest';
import { EpicGraphPlan } from '@org/llm-domain-chat';
import { cloneEpicPlan, updateWorkPackageInPlan } from './epic-plan.helpers';
import { buildEpicWaveLayout } from './epic-wave-layout';

describe('epic-wave-layout', () => {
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

  it('isolates competitive (agentCount > 1) packages in editable mode and merges them when tuned down to 1', () => {
    const initialLayout = buildEpicWaveLayout(samplePlan, { editable: true });
    expect(initialLayout.hasCycle).toBe(false);
    expect(initialLayout.lanes).toHaveLength(4);
    expect(initialLayout.lanes[0].badge).toBe('Gate');
    expect(initialLayout.lanes[1].badge).toBe('2 Parallel');
    expect(initialLayout.lanes[2].badge).toBe('2 Agents');

    const tuned = updateWorkPackageInPlan(cloneEpicPlan(samplePlan), {
      ...samplePlan.packages[3],
      agentCount: 1,
    });
    const repackedLayout = buildEpicWaveLayout(tuned, { editable: true });
    expect(repackedLayout.lanes).toHaveLength(3);
    expect(repackedLayout.lanes[2].badge).toBe('2 Parallel');
  });

  it('computes operational phase statuses (Done, Has Issue, Reviewing Wave, Not Started) and activeWaveIndex', () => {
    const operationalPlan: EpicGraphPlan = {
      ...samplePlan,
      packages: [
        { ...samplePlan.packages[0], status: 'completed', attempt: 1 },
        { ...samplePlan.packages[1], status: 'completed', attempt: 1 },
        {
          ...samplePlan.packages[2],
          status: 'pending',
          recoveryGuidance: 'wave_reviewer: filter part.Thought',
          attempt: 1,
        },
        { ...samplePlan.packages[3], status: 'pending', attempt: 0 },
        { ...samplePlan.packages[4], status: 'pending', attempt: 0 },
      ],
    };

    const layout = buildEpicWaveLayout(operationalPlan, {
      editable: false,
      focusedWaveIndex: 1,
    });

    expect(layout.lanes[0].status).toBe('done');
    expect(layout.lanes[0].badge).toBe('Done');
    expect(layout.lanes[1].status).toBe('has_issue');
    expect(layout.lanes[1].badge).toBe('Has Issue');
    expect(layout.lanes[1].isFocused).toBe(true);
    expect(layout.lanes[2].status).toBe('not_started');
    expect(layout.lanes[2].badge).toBe('Not Started');
    expect(layout.activeWaveIndex).toBe(1);

    // Inter-wave transition: Phase 1 completed, Phase 2 not yet started, orchestrator running wave_reviewer
    const interWavePlan: EpicGraphPlan = {
      ...samplePlan,
      packages: [
        { ...samplePlan.packages[0], status: 'completed', attempt: 1 },
        { ...samplePlan.packages[1], status: 'pending', attempt: 0 },
        { ...samplePlan.packages[2], status: 'pending', attempt: 0 },
        { ...samplePlan.packages[3], status: 'pending', attempt: 0 },
        { ...samplePlan.packages[4], status: 'pending', attempt: 0 },
      ],
    };
    const interWaveLayout = buildEpicWaveLayout(interWavePlan, {
      editable: false,
      isOrchestratorActive: true,
    });
    expect(interWaveLayout.lanes[0].status).toBe('reviewing');
    expect(interWaveLayout.lanes[0].badge).toBe('Reviewing Wave');
    expect(interWaveLayout.activeWaveIndex).toBe(0);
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

    const layout = buildEpicWaveLayout(cyclic, { editable: true });
    expect(layout.hasCycle).toBe(true);
    expect(layout.unscheduledPackageIds).toEqual(['wp-a', 'wp-b']);
    expect(layout.lanes[0].status).toBe('cycle');
  });
});