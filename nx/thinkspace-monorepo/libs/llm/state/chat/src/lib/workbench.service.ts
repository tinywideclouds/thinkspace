import { Injectable, computed, effect, inject, signal, untracked } from '@angular/core';
import { HttpClient, HttpParams } from '@angular/common/http';
import { firstValueFrom } from 'rxjs';
import { ThinkspaceStateService } from './thinkspace-state.service';

export interface WorkbenchEntry {
  path: string;
  name: string;
  isDir: boolean;
  sizeBytes?: number;
  ref?: string;
}

export interface WorkbenchProposal {
  candidateId: string;
  status: string;
  commitSha: string;
  message: string;
}

export interface WorkbenchStatus {
  baseBranch: string;
  currentRef: string;
  isPreview: boolean;
  previewCandidateId: string;
  branches: string[];
  activeCandidates: string[];
  proposals?: WorkbenchProposal[];
  heads?: Record<string, string>;
}

export interface WorkbenchFilePreview {
  path: string;
  ref: string;
  content: string;
  sizeBytes: number;
  truncated: boolean;
  isBinary: boolean;
  language: string;
}

@Injectable({ providedIn: 'root' })
export class WorkbenchService {
  private httpClient = inject(HttpClient);
  private thinkspace = inject(ThinkspaceStateService);

  public activeBranch = signal<string>('main');
  public branches = signal<string[]>(['main']);
  public baseRef = signal<string>('main');
  public selectedRef = signal<string>('');
  public previewCandidateId = signal<string | null>(null);

  public currentDirectory = signal<string>('');
  public entries = signal<WorkbenchEntry[]>([]);

  public selectedFilePath = signal<string | null>(null);
  public fileContent = signal<string>('');
  public filePreview = signal<WorkbenchFilePreview | null>(null);
  public isLoadingFile = signal<boolean>(false);
  public fileError = signal<string | null>(null);

  public effectiveRef = computed<string>(
    () => this.selectedRef() || this.previewCandidateId() || this.activeBranch() || 'main'
  );

  public isPreviewing = computed<boolean>(() => this.previewCandidateId() !== null);

  constructor() {
    effect(() => {
      this.thinkspace.activeSpaceId();
      this.thinkspace.activeChatId();
      untracked(() => this.reset());
    });
  }

  public reset(): void {
    this.baseRef.set('main');
    this.selectedRef.set('');
    this.previewCandidateId.set(null);
    this.currentDirectory.set('');
    this.entries.set([]);
    this.selectedFilePath.set(null);
    this.fileContent.set('');
    this.filePreview.set(null);
    this.fileError.set(null);
  }

  public setBranch(branch: string): void {
    this.activeBranch.set(branch);
    this.baseRef.set(branch);
    if (!this.branches().includes(branch)) {
      this.branches.update((list) => [...list, branch]);
    }
    this.selectedRef.set(branch);
  }

  public setRef(ref: string): void {
    this.selectedRef.set(ref);
  }

  public setPreviewCandidate(candidateId: string | null): void {
    this.previewCandidateId.set(candidateId);
    if (candidateId) {
      this.selectedRef.set(candidateId);
    }
  }

  public setDirectoryEntries(directory: string, entries: WorkbenchEntry[]): void {
    this.currentDirectory.set(directory);
    this.entries.set(entries);
  }

  public async fetchStatus(baseBranch?: string): Promise<WorkbenchStatus> {
    const spaceId = this.thinkspace.activeSpaceId();
    if (!spaceId) {
      throw new Error('No active space selected.');
    }

    const branch = baseBranch ?? this.baseRef();
    const params = new HttpParams().set('base_branch', branch);
    const url = `/api/spaces/${encodeURIComponent(spaceId)}/workbench/status`;

    const status = await firstValueFrom(this.httpClient.get<WorkbenchStatus>(url, { params }));
    if (status.baseBranch) {
      this.activeBranch.set(status.baseBranch);
      this.baseRef.set(status.baseBranch);
    }
    if (Array.isArray(status.branches) && status.branches.length > 0) {
      this.branches.set(status.branches);
    }
    this.previewCandidateId.set(status.isPreview && status.previewCandidateId ? status.previewCandidateId : null);
    return status;
  }

  public async fetchTree(ref?: string, baseBranch?: string): Promise<WorkbenchEntry[]> {
    const spaceId = this.thinkspace.activeSpaceId();
    if (!spaceId) {
      throw new Error('No active space selected.');
    }

    const targetRef = ref ?? this.effectiveRef();
    const branch = baseBranch ?? this.baseRef();
    const params = new HttpParams()
      .set('base_branch', branch)
      .set('ref', targetRef);
    const url = `/api/spaces/${encodeURIComponent(spaceId)}/workbench/tree`;

    const entries = await firstValueFrom(this.httpClient.get<WorkbenchEntry[]>(url, { params }));
    this.entries.set(entries);
    return entries;
  }

  public async selectFile(path: string, ref?: string): Promise<string> {
    const targetRef = ref ?? this.effectiveRef();
    this.selectedRef.set(targetRef);
    this.selectedFilePath.set(path);
    this.fileError.set(null);
    this.isLoadingFile.set(true);

    try {
      const preview = await this.inspectFile(path, targetRef);
      if (this.selectedFilePath() === path) {
        this.filePreview.set(preview);
        this.fileContent.set(preview.content);
      }
      return preview.content;
    } catch (error) {
      if (this.selectedFilePath() === path) {
        this.fileError.set(`Failed to load ${path}`);
      }
      throw error;
    } finally {
      if (this.selectedFilePath() === path) {
        this.isLoadingFile.set(false);
      }
    }
  }

  public async inspectCandidateFile(candidateId: string, path: string): Promise<string> {
    this.selectedRef.set(candidateId);
    return this.selectFile(path, candidateId);
  }

  public async inspectFile(path: string, ref: string, baseBranch?: string): Promise<WorkbenchFilePreview> {
    const spaceId = this.thinkspace.activeSpaceId();
    if (!spaceId) {
      throw new Error('No active space selected.');
    }

    const branch = baseBranch ?? this.baseRef();
    const params = new HttpParams()
      .set('base_branch', branch)
      .set('ref', ref)
      .set('path', path);
    const url = `/api/spaces/${encodeURIComponent(spaceId)}/workbench/file`;

    try {
      return await firstValueFrom(this.httpClient.get<WorkbenchFilePreview>(url, { params }));
    } catch (error) {
      console.error(`[WorkbenchService] Failed to load file preview for ${path} at ref ${ref}`, error);
      throw error;
    }
  }

  /**
   * Fetches file content at ref via the read-only workbench file inspection endpoint.
   */
  public async getFileContent(path: string, ref: string): Promise<string> {
    const preview = await this.inspectFile(path, ref);
    return preview.content;
  }
}