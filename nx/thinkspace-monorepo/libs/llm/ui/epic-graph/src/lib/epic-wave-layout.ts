import { EpicGraphPlan, WorkPackage } from '@org/llm-domain-chat';
import { normalizeRelativePath } from '@org/core-file-utils';
import {
  DagEdge,
  RectBounds,
  WaveLaneColumn,
  WaveLaneStatus,
  buildConnectorPath,
  computeBounds,
  scheduleKahnWaves,
} from '@org/core-ui-graph';
import {
  EPIC_HEADER_OFFSET_Y,
  EPIC_LANE_PADDING_X,
  EPIC_LANE_WIDTH,
  EPIC_NODE_GAP_Y,
  EPIC_NODE_HEIGHT,
  EPIC_NODE_WIDTH,
  EpicWaveLayoutOptions,
  EpicWaveLayoutResult,
  PositionedWorkPackageNode,
} from './epic-graph.models';
import { detectIndependentFileOverlaps } from './epic-plan.helpers';

function computeOperationalWaveMeta(packages: WorkPackage[]): {
  status: WaveLaneStatus;
  badge: string;
  accent: WaveLaneColumn['accent'];
} {
  const hasHardFailure = packages.some(
    (p) =>
      p.status === 'failed' ||
      p.status === 'blocked' ||
      (p.status !== 'completed' && Boolean(p.failureTrace))
  );
  const hasReworkIssue = packages.some(
    (p) =>
      p.status !== 'completed' &&
      Boolean(
        p.recoveryGuidance && p.recoveryGuidance.toLowerCase().includes('wave_reviewer')
      )
  );

  if (hasHardFailure || hasReworkIssue) {
    return { status: 'has_issue', badge: 'Has Issue', accent: 'red' };
  }

  if (packages.some((p) => p.status === 'running')) {
    return { status: 'running', badge: 'Running', accent: 'indigo' };
  }

  const completedCount = packages.filter(
    (p) => p.status === 'completed' || p.status === 'skipped'
  ).length;
  if (packages.length > 0 && completedCount === packages.length) {
    return { status: 'done', badge: 'Done', accent: 'emerald' };
  }

  if (completedCount > 0) {
    return {
      status: 'running',
      badge: `${completedCount}/${packages.length} Done`,
      accent: 'indigo',
    };
  }

  return { status: 'not_started', badge: 'Not Started', accent: 'default' };
}

export function buildEpicWaveLayout(
  plan: EpicGraphPlan | null | undefined,
  options: EpicWaveLayoutOptions = {}
): EpicWaveLayoutResult {
  const packages = plan?.packages ?? [];
  if (packages.length === 0) {
    return {
      nodes: [],
      edges: [],
      lanes: [],
      waveBounds: [],
      bounds: null,
      activeWaveIndex: null,
      hasCycle: false,
      unscheduledPackageIds: [],
      fileOverlaps: [],
    };
  }

  const editable = Boolean(options.editable);
  const focusedWaveIndex = options.focusedWaveIndex ?? null;

  const schedule = scheduleKahnWaves(
    packages.map((pkg) => ({
      id: pkg.id,
      dependsOn: pkg.dependsOn,
      resourceKeys: (pkg.targetFiles ?? []).map(normalizeRelativePath).filter(Boolean),
      exclusive: (pkg.agentCount ?? 1) > 1,
      pkg,
    }))
  );

  const scheduledIds = new Set<string>();
  for (const wave of schedule.waves) {
    for (const n of wave.nodes) {
      scheduledIds.add(n.id);
    }
  }

  const unscheduled = packages.filter((p) => !scheduledIds.has(p.id));
  const allWaveGroups = schedule.waves.map((w) => ({
    waveIndex: w.waveIndex,
    isCompetitive: w.isExclusive,
    packages: w.nodes.map((n) => n.pkg),
  }));

  if (unscheduled.length > 0) {
    allWaveGroups.push({
      waveIndex: allWaveGroups.length,
      isCompetitive: false,
      packages: unscheduled,
    });
  }

  const maxColumnCount = Math.max(1, ...allWaveGroups.map((g) => g.packages.length));
  const maxColumnHeight =
    maxColumnCount * EPIC_NODE_HEIGHT + Math.max(0, maxColumnCount - 1) * EPIC_NODE_GAP_Y;
  const laneTotalHeight = EPIC_HEADER_OFFSET_Y + maxColumnHeight + 36;

  const nodes: PositionedWorkPackageNode[] = [];
  const lanes: WaveLaneColumn[] = [];
  const waveBounds: RectBounds[] = [];
  let activeWaveIndex: number | null = null;

  for (const group of allWaveGroups) {
    const colX = group.waveIndex * EPIC_LANE_WIDTH;
    const isCyclicFallback =
      unscheduled.length > 0 && group.waveIndex === allWaveGroups.length - 1;

    let badge: string | undefined;
    let accent: WaveLaneColumn['accent'] = 'default';
    let status: WaveLaneStatus = 'planned';

    if (isCyclicFallback) {
      badge = 'Cycle';
      accent = 'red';
      status = 'cycle';
    } else if (editable) {
      const firstPkg = group.packages[0];
      const anyGate = group.packages.some((p) => p.requireGate);
      if (group.isCompetitive && firstPkg) {
        badge = `${firstPkg.agentCount} Agents`;
        accent = 'indigo';
      } else if (anyGate) {
        badge = 'Gate';
        accent = 'amber';
      } else if (group.packages.length > 1) {
        badge = `${group.packages.length} Parallel`;
        accent = 'indigo';
      } else {
        badge = 'Planned';
        accent = 'default';
      }
    } else {
      const opMeta = computeOperationalWaveMeta(group.packages);
      badge = opMeta.badge;
      accent = opMeta.accent;
      status = opMeta.status;
      if (
        activeWaveIndex === null &&
        (status === 'running' || status === 'has_issue')
      ) {
        activeWaveIndex = group.waveIndex;
      }
    }

    lanes.push({
      key: `wave-${group.waveIndex}`,
      index: group.waveIndex,
      title: isCyclicFallback ? 'Unscheduled (Cycle)' : `Phase ${group.waveIndex + 1}`,
      subtitle:
        group.packages.length === 1
          ? '1 work package'
          : `${group.packages.length} parallel packages`,
      x: colX,
      width: EPIC_LANE_WIDTH,
      badge,
      accent,
      status,
      isFocused: focusedWaveIndex === group.waveIndex,
    });

    const colContentHeight =
      group.packages.length * EPIC_NODE_HEIGHT +
      Math.max(0, group.packages.length - 1) * EPIC_NODE_GAP_Y;
    const verticalOffset =
      EPIC_HEADER_OFFSET_Y + Math.max(0, (maxColumnHeight - colContentHeight) / 2);

    const groupNodeRects: RectBounds[] = [
      { x: colX, y: 0, width: EPIC_LANE_WIDTH, height: EPIC_HEADER_OFFSET_Y },
    ];

    group.packages.forEach((pkg, rowIdx) => {
      const nodeX = colX + EPIC_LANE_PADDING_X;
      const nodeY = verticalOffset + rowIdx * (EPIC_NODE_HEIGHT + EPIC_NODE_GAP_Y);
      nodes.push({
        id: pkg.id,
        waveIndex: group.waveIndex,
        x: nodeX,
        y: nodeY,
        width: EPIC_NODE_WIDTH,
        height: EPIC_NODE_HEIGHT,
        data: pkg,
      });
      groupNodeRects.push({
        x: colX,
        y: nodeY - 16,
        width: EPIC_LANE_WIDTH,
        height: EPIC_NODE_HEIGHT + 32,
      });
    });

    waveBounds.push(
      computeBounds(groupNodeRects) ?? {
        x: colX,
        y: 0,
        width: EPIC_LANE_WIDTH,
        height: laneTotalHeight,
      }
    );
  }

  if (!editable && activeWaveIndex === null) {
    const anyCompleted = lanes.some((l) => l.status === 'done');
    const firstPending = lanes.findIndex((l) => l.status === 'not_started');
    if (anyCompleted && firstPending >= 0) {
      activeWaveIndex = firstPending;
    }
  }

  const nodeById = new Map(nodes.map((n) => [n.id, n]));
  const edges: DagEdge[] = [];

  for (const node of nodes) {
    for (const rawDep of node.data.dependsOn ?? []) {
      const parent = nodeById.get(rawDep.trim());
      if (parent) {
        edges.push({
          id: `${parent.id}->${node.id}`,
          sourceId: parent.id,
          targetId: node.id,
          pathData: buildConnectorPath(parent, node, 'LR'),
        });
      }
    }
  }

  const rectList: RectBounds[] = [
    ...nodes.map((n) => ({ x: n.x, y: n.y, width: n.width, height: n.height })),
    ...lanes.map((l) => ({
      x: l.x,
      y: 0,
      width: l.width,
      height: laneTotalHeight,
    })),
  ];

  return {
    nodes,
    edges,
    lanes,
    waveBounds,
    bounds: computeBounds(rectList),
    activeWaveIndex,
    hasCycle: schedule.hasCycle,
    unscheduledPackageIds: unscheduled.map((p) => p.id),
    fileOverlaps: detectIndependentFileOverlaps(packages),
  };
}