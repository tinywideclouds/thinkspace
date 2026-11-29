import { Component, computed, input, output } from '@angular/core';
import { CommonModule } from '@angular/common';
import { WorkPackage } from '@org/llm-core-facade';
import { InspectedFileChange } from '@org/llm-state-chat';
import { NodeInspectorFileRequest } from '@org/llm-ui-node-inspector';
import { cloneWorkPackage } from '../epic-graph.models';

@Component({
  selector: 'llm-work-package-inspector',
  standalone: true,
  imports: [CommonModule],
  templateUrl: './work-package-inspector.component.html',
  host: {
    class: 'block w-full h-full',
  },
})
export class WorkPackageInspectorComponent {
  public pkg = input.required<WorkPackage>();
  public allPackages = input<WorkPackage[]>([]);
  public editable = input<boolean>(false);
  public candidateChanges = input<InspectedFileChange[]>([]);
  public activeFilePath = input<string | null>(null);
  public canOpenExecutionTrace = input<boolean>(false);

  public packageUpdated = output<WorkPackage>();
  public requestFileInspect = output<NodeInspectorFileRequest>();
  public openExecutionTrace = output<string>();
  public openSubGraph = output<WorkPackage>();
  public closed = output<void>();

  public availableDependencies = computed<WorkPackage[]>(() => {
    const currentId = this.pkg().id;
    return this.allPackages().filter((p) => p.id !== currentId);
  });

  public targetFilesText = computed<string>(() => {
    return (this.pkg().targetFiles ?? []).join('\n');
  });

  public hasSubGraph = computed<boolean>(() => {
    const cur = this.pkg();
    return Boolean(cur.subFlowId) || cur.agentCount > 1;
  });

  public hasDependency(depId: string): boolean {
    return (this.pkg().dependsOn ?? []).includes(depId);
  }

  public onTitleInput(event: Event): void {
    const value = (event.target as HTMLInputElement).value;
    const next = cloneWorkPackage(this.pkg());
    next.title = value;
    this.packageUpdated.emit(next);
  }

  public onInstructionInput(event: Event): void {
    const value = (event.target as HTMLTextAreaElement).value;
    const next = cloneWorkPackage(this.pkg());
    next.instruction = value;
    this.packageUpdated.emit(next);
  }

  public setAgentCount(count: number): void {
    const clamped = Math.max(1, Math.min(3, Math.round(count)));
    const next = cloneWorkPackage(this.pkg());
    next.agentCount = clamped;
    this.packageUpdated.emit(next);
  }

  public toggleRequireGate(): void {
    const next = cloneWorkPackage(this.pkg());
    next.requireGate = !next.requireGate;
    this.packageUpdated.emit(next);
  }

  public onTargetFilesInput(event: Event): void {
    const raw = (event.target as HTMLTextAreaElement).value;
    const lines = raw
      .split(/\r?\n/)
      .map((l) => l.trim())
      .filter(Boolean);
    const next = cloneWorkPackage(this.pkg());
    next.targetFiles = Array.from(new Set(lines));
    this.packageUpdated.emit(next);
  }

  public toggleDependency(depId: string): void {
    const next = cloneWorkPackage(this.pkg());
    const set = new Set(next.dependsOn);
    if (set.has(depId)) {
      set.delete(depId);
    } else {
      set.add(depId);
    }
    next.dependsOn = Array.from(set);
    this.packageUpdated.emit(next);
  }

  public inspectChangedFile(change: InspectedFileChange): void {
    const ref =
      change.targetRef ||
      (change.candidateId ? `candidate/${change.candidateId}` : 'main');
    this.requestFileInspect.emit({
      path: change.path,
      oldPath: change.oldPath,
      status: change.status,
      additions: change.additions,
      deletions: change.deletions,
      ref,
      baseRef: change.baseRef,
      candidateId: change.candidateId,
    });
  }

  public inspectTargetFile(path: string): void {
    const candId = this.pkg().candidateId;
    const ref = candId ? `candidate/${candId}` : 'main';
    this.requestFileInspect.emit({
      path,
      status: 'modified',
      ref,
      candidateId: candId || undefined,
    });
  }
}