export interface WorkbenchTreeEntry {
  path: string;
  name: string;
  isDir: boolean;
  sizeBytes: number;
}

export interface FileMutationRecord {
  path: string;
  content?: Uint8Array;
  deleted: boolean;
}

export interface WorkbenchFileSnapshot {
  path: string;
  content: Uint8Array;
  tokenCount?: number;
}

export interface PluginFileWorkspace {
  readonly rootDir: string | null;
  readFile(relPath: string): Promise<Uint8Array>;
  readTextFile(relPath: string): Promise<string>;
  writeFile(relPath: string, content: Uint8Array | string): Promise<void>;
  removeFile(relPath: string): Promise<void>;
  mkdirAll(relDir: string): Promise<void>;
  exists(relPath: string): Promise<boolean>;
  listTree(): Promise<WorkbenchTreeEntry[]>;
}

export interface CommandExecutionResult {
  output: string;
  exitCode: number;
  timedOut: boolean;
}

export function estimateTextTokens(text: string): number {
  if (!text) {
    return 0;
  }
  return Math.max(1, Math.ceil(Buffer.byteLength(text, 'utf8') / 4));
}