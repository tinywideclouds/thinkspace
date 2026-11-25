import { Injectable, computed, signal } from '@angular/core';
import { WorkbenchEntry, WorkbenchFilePreview, WorkbenchStatus } from '@org/llm-state-chat';
import rawMockGraph from './mock-graph.json';

interface MockGraphWithFiles {
  files?: Record<string, string>;
}

const mockGraphData = rawMockGraph as unknown as MockGraphWithFiles;

@Injectable({ providedIn: 'root' })
export class MockWorkbenchService {
  public activeBranch = signal<string>('main');
  public branches = signal<string[]>(['main', 'feature/auth']);
  public baseRef = signal<string>('main');
  public selectedRef = signal<string>('');
  public previewCandidateId = signal<string | null>(null);

  public currentDirectory = signal<string>('');
  public entries = signal<WorkbenchEntry[]>([
    { path: 'src', name: 'src', isDir: true },
    { path: 'src/main.go', name: 'main.go', isDir: false, sizeBytes: 240, ref: 'ref-123.go' },
    { path: 'src/user.go', name: 'user.go', isDir: false, sizeBytes: 310, ref: 'ref-124.go' },
  ]);

  public selectedFilePath = signal<string | null>(null);
  public fileContent = signal<string>('');
  public filePreview = signal<WorkbenchFilePreview | null>(null);
  public isLoadingFile = signal<boolean>(false);
  public fileError = signal<string | null>(null);

  public effectiveRef = computed<string>(
    () => this.selectedRef() || this.previewCandidateId() || this.activeBranch() || 'main'
  );

  public isPreviewing = computed<boolean>(() => this.previewCandidateId() !== null);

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
    const branch = baseBranch ?? this.baseRef();
    return {
      baseBranch: branch,
      currentRef: this.effectiveRef(),
      isPreview: this.isPreviewing(),
      previewCandidateId: this.previewCandidateId() ?? '',
      branches: this.branches(),
      activeCandidates: [],
    };
  }

  public async fetchTree(ref?: string, _baseBranch?: string): Promise<WorkbenchEntry[]> {
    if (ref) {
      this.selectedRef.set(ref);
    }
    return this.entries();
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

  public async inspectFile(path: string, ref: string, _baseBranch?: string): Promise<WorkbenchFilePreview> {
    await new Promise((resolve) => setTimeout(resolve, 200));

    const files = mockGraphData.files ?? {};
    const content = files[ref];

    if (content === undefined) {
      throw new Error(`[Mock] File ref "${ref}" not found in mock-graph.json 'files' directory.`);
    }

    return {
      path,
      ref,
      content,
      sizeBytes: content.length,
      truncated: false,
      isBinary: false,
      language: path.endsWith('.go') ? 'go' : path.endsWith('.ts') ? 'typescript' : 'text',
    };
  }

  public async getFileContent(path: string, ref: string): Promise<string> {
    const preview = await this.inspectFile(path, ref);
    return preview.content;
  }
}