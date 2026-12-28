import { Injectable, inject } from '@angular/core';
import { HttpClient, HttpParams } from '@angular/common/http';
import { firstValueFrom } from 'rxjs';
import {
  CandidateDiffResult,
  CreateSourceRootInput,
  DEFAULT_SOURCE_ROOT_ID,
  PipeWorkbenchRequest,
  PipeWorkbenchResult,
  SourceRoot,
  UpdateSourceRootInput,
  WorkbenchEntry,
  WorkbenchFilePreview,
  WorkbenchStatus,
  normalizeSourceRootId,
  parsePipeWorkbenchResult,
} from '@org/llm-domain-workbench';
import { WorkbenchRestFacade } from '@org/llm-facade-workbench';

function withOptionalRootParam(params: HttpParams, sourceRoot?: string): HttpParams {
  if (!sourceRoot) {
    return params;
  }
  const norm = normalizeSourceRootId(sourceRoot);
  if (norm === DEFAULT_SOURCE_ROOT_ID && sourceRoot.trim() === '') {
    return params;
  }
  return params.set('root', norm);
}

@Injectable({ providedIn: 'root' })
export class WorkbenchApiService {
  private httpClient = inject(HttpClient);

  public async getRoots(spaceId: string): Promise<SourceRoot[]> {
    const url = `/api/spaces/${encodeURIComponent(spaceId)}/workbench/roots`;
    const raw = await firstValueFrom(this.httpClient.get<unknown>(url));
    return WorkbenchRestFacade.parseSourceRootList(raw);
  }

  public async createRoot(
    spaceId: string,
    input: CreateSourceRootInput
  ): Promise<SourceRoot> {
    const url = `/api/spaces/${encodeURIComponent(spaceId)}/workbench/roots`;
    const body = WorkbenchRestFacade.buildCreateSourceRootBody(input);
    const raw = await firstValueFrom(this.httpClient.post<unknown>(url, body));
    return WorkbenchRestFacade.parseSourceRoot(raw);
  }

  public async updateRoot(
    spaceId: string,
    rootId: string,
    input: UpdateSourceRootInput
  ): Promise<SourceRoot> {
    const url = `/api/spaces/${encodeURIComponent(
      spaceId
    )}/workbench/roots/${encodeURIComponent(normalizeSourceRootId(rootId))}`;
    const body = WorkbenchRestFacade.buildUpdateSourceRootBody(input);
    const raw = await firstValueFrom(this.httpClient.patch<unknown>(url, body));
    return WorkbenchRestFacade.parseSourceRoot(raw);
  }

  public async getStatus(
    spaceId: string,
    baseBranch: string,
    sourceRoot?: string
  ): Promise<WorkbenchStatus> {
    const params = withOptionalRootParam(
      new HttpParams().set('base_branch', baseBranch),
      sourceRoot
    );
    const url = `/api/spaces/${encodeURIComponent(spaceId)}/workbench/status`;
    const raw = await firstValueFrom(this.httpClient.get<unknown>(url, { params }));
    return WorkbenchRestFacade.parseWorkbenchStatus(raw);
  }

  public async getTree(
    spaceId: string,
    ref: string,
    baseBranch: string,
    sourceRoot?: string
  ): Promise<WorkbenchEntry[]> {
    const params = withOptionalRootParam(
      new HttpParams().set('base_branch', baseBranch).set('ref', ref),
      sourceRoot
    );
    const url = `/api/spaces/${encodeURIComponent(spaceId)}/workbench/tree`;
    const raw = await firstValueFrom(this.httpClient.get<unknown>(url, { params }));
    return WorkbenchRestFacade.parseWorkbenchTree(raw);
  }

  public async getFilePreview(
    spaceId: string,
    path: string,
    ref: string,
    baseBranch: string,
    sourceRoot?: string
  ): Promise<WorkbenchFilePreview> {
    const params = withOptionalRootParam(
      new HttpParams()
        .set('base_branch', baseBranch)
        .set('ref', ref)
        .set('path', path),
      sourceRoot
    );
    const url = `/api/spaces/${encodeURIComponent(spaceId)}/workbench/file`;
    const raw = await firstValueFrom(this.httpClient.get<unknown>(url, { params }));
    return WorkbenchRestFacade.parseFilePreview(raw);
  }

  public async getCandidateDiff(
    spaceId: string,
    candidateId: string,
    baseBranch: string,
    sourceRoot?: string
  ): Promise<CandidateDiffResult> {
    const params = withOptionalRootParam(
      new HttpParams()
        .set('base_branch', baseBranch)
        .set('candidate_id', candidateId),
      sourceRoot
    );
    const url = `/api/spaces/${encodeURIComponent(spaceId)}/workbench/diff`;
    const raw = await firstValueFrom(this.httpClient.get<unknown>(url, { params }));
    return WorkbenchRestFacade.parseCandidateDiff(raw);
  }

  public async pipeToWorkbench(
    spaceId: string,
    request: PipeWorkbenchRequest
  ): Promise<PipeWorkbenchResult> {
    const url = `/api/spaces/${encodeURIComponent(spaceId)}/workbench/pipe`;
    const body: PipeWorkbenchRequest = {
      uri: request.uri.trim(),
      ...(request.command?.trim() ? { command: request.command.trim() } : {}),
      ...(request.sourceRoot?.trim() ? { sourceRoot: request.sourceRoot.trim() } : {}),
      ...(request.path?.trim() ? { path: request.path.trim() } : {}),
      ...(request.chatId?.trim() ? { chatId: request.chatId.trim() } : {}),
      ...(request.recordTurn !== undefined ? { recordTurn: request.recordTurn } : {}),
    };
    const raw = await firstValueFrom(this.httpClient.post<unknown>(url, body));
    return parsePipeWorkbenchResult(raw);
  }
}