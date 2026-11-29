import { describe, it, expect } from 'vitest';
import { EpicGraphPlan } from '@org/llm-core-facade';
import {
  cloneEpicPlan,
  detectIndependentFileOverlaps,
  getWaveFanInMode,
  setPhaseFanInModeInPlan,
  updateWorkPackageInPlan,
} from './epic-plan.helpers';

describe('epic-plan.helpers', () => {
  const basePlan: EpicGraphPlan = {
    goal: 'Clean helpers',
    invariants: 'Pure models',
    packages: [
      {
        id: 'wp-1',
        title: 'Root',
        instruction: 'Do 1',
        dependsOn: [],
        targetFiles: ['src/shared.go'],
        agentCount: 1,
        requireGate: false,
        status: 'pending',
        attempt: 0,
      },
      {
        id: 'wp-2',
        title: 'Branch A',
        instruction: 'Do 2',
        dependsOn: ['wp-1'],
        targetFiles: ['src/collide.go'],
        agentCount: 1,
        requireGate: false,
        status: 'pending',
        attempt: 0,
      },
      {
        id: 'wp-3',
        title: 'Branch B',
        instruction: 'Do 3',
        dependsOn: ['wp-1'],
        targetFiles: ['src/collide.go'],
        agentCount: 1,
        requireGate: false,
        status: 'pending',
        attempt: 0,
      },
    ],
  };

  it('immutably clones plans, updates individual packages, and configures phase fan-in modes', () => {
    const cloned = cloneEpicPlan(basePlan);
    const updated = updateWorkPackageInPlan(cloned, {
      ...basePlan.packages[1],
      agentCount: 3,
    });

    expect(basePlan.packages[1].agentCount).toBe(1);
    expect(updated.packages[1].agentCount).toBe(3);

    expect(getWaveFanInMode(updated, 1)).toBe('timeline_review');
    const withPhaseMode = setPhaseFanInModeInPlan(updated, 1, 'brief_receipt');
    expect(getWaveFanInMode(withPhaseMode, 1)).toBe('brief_receipt');
    expect(getWaveFanInMode(withPhaseMode, 0)).toBe('timeline_review');
  });

  it('flags file overlaps only between independent (non-ancestor) packages', () => {
    // wp-2 and wp-3 are independent siblings touching src/collide.go
    expect(detectIndependentFileOverlaps(basePlan.packages)).toEqual([
      { file: 'src/collide.go', packageIds: ['wp-2', 'wp-3'] },
    ]);

    // If wp-3 depends on wp-2, they are sequential by dependency -> no overlap notice
    const sequential = updateWorkPackageInPlan(basePlan, {
      ...basePlan.packages[2],
      dependsOn: ['wp-2'],
    });
    expect(detectIndependentFileOverlaps(sequential.packages)).toEqual([]);
  });
});