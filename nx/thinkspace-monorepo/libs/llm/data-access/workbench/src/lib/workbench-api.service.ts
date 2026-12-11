import { Injectable, inject } from '@angular/core';
import { HttpClient, HttpParams } from '@angular/common/http';
import { firstValueFrom } from 'rxjs';
import {
  CandidateDiffResult,
  WorkbenchEntry,
  WorkbenchFilePreview,
  WorkbenchStatus,
} from '@org/llm-domain-workbench';
import { WorkbenchRestFacade } from '@org/llm-facade-workbench';

@Injectable({ providedIn: 'root' })
export class WorkbenchApiService {
  private httpClient = inject(HttpClient);

  public async getStatus(spaceId: string, baseBranch: string): Promise<WorkbenchStatus> {
    const params = new HttpParams().set('base_branch', baseBranch);
    const url = `/api/spaces/${encodeURIComponent(spaceId)}/workbench/status`;
    const raw = await firstValueFrom(this.httpClient.get<unknown>(url, { params }));
    return WorkbenchRestFacade.parseWorkbenchStatus(raw);
  }

  public async getTree(
    spaceId: string,
    ref: string,
    baseBranch: string
  ): Promise<WorkbenchEntry[]> {
    const params = new HttpParams().set('base_branch', baseBranch).set('ref', ref);
    const url = `/api/spaces/${encodeURIComponent(spaceId)}/workbench/tree`;
    const raw = await firstValueFrom(this.httpClient.get<unknown>(url, { params }));
    return WorkbenchRestFacade.parseWorkbenchTree(raw);
  }

  public async getFilePreview(
    spaceId: string,
    path: string,
    ref: string,
    baseBranch: string
  ): Promise<WorkbenchFilePreview> {
    const params = new HttpParams()
      .set('base_branch', baseBranch)
      .set('ref', ref)
      .set('path', path);
    const url = `/api/spaces/${encodeURIComponent(spaceId)}/workbench/file`;
    const raw = await firstValueFrom(this.httpClient.get<unknown>(url, { params }));
    return WorkbenchRestFacade.parseFilePreview(raw);
  }

  public async getCandidateDiff(
    spaceId: string,
    candidateId: string,
    baseBranch: string
  ): Promise<CandidateDiffResult> {
    const params = new HttpParams()
      .set('base_branch', baseBranch)
      .set('candidate_id', candidateId);
    const url = `/api/spaces/${encodeURIComponent(spaceId)}/workbench/diff`;
    const raw = await firstValueFrom(this.httpClient.get<unknown>(url, { params }));
    return WorkbenchRestFacade.parseCandidateDiff(raw);
  }
}