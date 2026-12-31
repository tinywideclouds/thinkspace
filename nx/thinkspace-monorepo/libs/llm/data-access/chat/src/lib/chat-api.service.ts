import { Injectable, inject } from '@angular/core';
import { HttpClient, HttpParams } from '@angular/common/http';
import { firstValueFrom } from 'rxjs';
import {
  BatchUpdateEventTagsInput,
  ContextRecipeComparison,
  ContextRecipeMeta,
  DigestKind,
  DigestMeta,
  GraphEvent,
  PatchDigestInput,
  RecipeInspectionMode,
} from '@org/llm-domain-chat';
import { ChatRestFacade } from '@org/llm-facade-chat';

@Injectable({ providedIn: 'root' })
export class ChatApiService {
  private httpClient = inject(HttpClient);

  public async getDigests(
    spaceId: string,
    chatId: string,
    cursor: string,
    limit: number,
    kind?: DigestKind
  ): Promise<DigestMeta[]> {
    let params = new HttpParams().set('cursor', cursor).set('limit', String(limit));
    if (kind) {
      params = params.set('kind', kind);
    }
    const url = `/api/spaces/${encodeURIComponent(spaceId)}/chats/${encodeURIComponent(
      chatId
    )}/digests`;
    const raw = await firstValueFrom(this.httpClient.get<unknown>(url, { params }));
    return ChatRestFacade.parseDigestList(raw);
  }

  public async patchDigest(
    spaceId: string,
    chatId: string,
    digestId: string,
    patch: PatchDigestInput
  ): Promise<DigestMeta> {
    const url = `/api/spaces/${encodeURIComponent(spaceId)}/chats/${encodeURIComponent(
      chatId
    )}/digests/${encodeURIComponent(digestId)}`;
    const raw = await firstValueFrom(
      this.httpClient.patch<unknown>(url, ChatRestFacade.buildPatchDigestBody(patch))
    );
    return ChatRestFacade.parseDigestMeta(raw);
  }

  public async batchUpdateEventTags(
    spaceId: string,
    chatId: string,
    input: BatchUpdateEventTagsInput
  ): Promise<GraphEvent[]> {
    const url = `/api/spaces/${encodeURIComponent(spaceId)}/chats/${encodeURIComponent(
      chatId
    )}/events/tags`;
    const raw = await firstValueFrom(
      this.httpClient.patch<unknown>(url, ChatRestFacade.buildBatchUpdateEventTagsBody(input))
    );
    return ChatRestFacade.parseBatchUpdateEventTagsResponse(raw);
  }

  public async getEventsByIds(
    spaceId: string,
    chatId: string,
    ids: string[]
  ): Promise<GraphEvent[]> {
    const params = new HttpParams().set('ids', ids.join(','));
    const url = `/api/spaces/${encodeURIComponent(spaceId)}/chats/${encodeURIComponent(
      chatId
    )}/events`;
    const raw = await firstValueFrom(this.httpClient.get<unknown>(url, { params }));
    return ChatRestFacade.parseGraphEvents(raw);
  }

  public async getEventsWindow(
    spaceId: string,
    chatId: string,
    cursor: string,
    limit: number,
    after?: string
  ): Promise<GraphEvent[]> {
    let params = new HttpParams().set('cursor', cursor).set('limit', String(limit));
    if (after) {
      params = params.set('after', after);
    }
    const url = `/api/spaces/${encodeURIComponent(spaceId)}/chats/${encodeURIComponent(
      chatId
    )}/events`;
    const raw = await firstValueFrom(this.httpClient.get<unknown>(url, { params }));
    return ChatRestFacade.parseGraphEvents(raw);
  }

  public async tombstoneEvent(
    spaceId: string,
    chatId: string,
    eventId: string
  ): Promise<void> {
    const url = `/api/spaces/${encodeURIComponent(spaceId)}/chats/${encodeURIComponent(
      chatId
    )}/events/${encodeURIComponent(eventId)}`;
    await firstValueFrom(this.httpClient.delete(url));
  }

  public async detachEvent(
    spaceId: string,
    chatId: string,
    eventId: string,
    reason: string
  ): Promise<void> {
    const url = `/api/spaces/${encodeURIComponent(spaceId)}/chats/${encodeURIComponent(
      chatId
    )}/events/${encodeURIComponent(eventId)}/detach`;
    await firstValueFrom(
      this.httpClient.post(url, ChatRestFacade.buildDetachEventBody(reason))
    );
  }

  public async pinEvent(
    spaceId: string,
    chatId: string,
    eventId: string,
    patch: { pinUi?: boolean; pinContext?: boolean }
  ): Promise<void> {
    const url = `/api/spaces/${encodeURIComponent(spaceId)}/chats/${encodeURIComponent(
      chatId
    )}/events/${encodeURIComponent(eventId)}/pin`;
    await firstValueFrom(
      this.httpClient.patch(url, ChatRestFacade.buildPinEventBody(patch))
    );
  }

  public async inspectContextRecipe(
    spaceId: string,
    chatId: string,
    recipeId: string,
    mode: RecipeInspectionMode = 'compare'
  ): Promise<ContextRecipeComparison> {
    const params = new HttpParams().set('mode', mode);
    const url = `/api/spaces/${encodeURIComponent(spaceId)}/chats/${encodeURIComponent(
      chatId
    )}/recipes/${encodeURIComponent(recipeId)}`;
    const raw = await firstValueFrom(this.httpClient.get<unknown>(url, { params }));
    return ChatRestFacade.parseRecipeInspection(raw);
  }

  public async listNodeRecipes(
    spaceId: string,
    chatId: string,
    nodeId: string
  ): Promise<ContextRecipeMeta[]> {
    const url = `/api/spaces/${encodeURIComponent(spaceId)}/chats/${encodeURIComponent(
      chatId
    )}/nodes/${encodeURIComponent(nodeId)}/recipes`;
    const raw = await firstValueFrom(this.httpClient.get<unknown>(url));
    return ChatRestFacade.parseContextRecipeList(raw);
  }

  public async getContextPreviewMarkdown(
    spaceId: string,
    chatId: string,
    previewId: string
  ): Promise<string> {
    const params = new HttpParams().set('space', spaceId);
    const url = `/api/previews/${encodeURIComponent(chatId)}/${encodeURIComponent(previewId)}`;
    return firstValueFrom(this.httpClient.get(url, { params, responseType: 'text' }));
  }
}