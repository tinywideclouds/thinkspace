import { Injectable, inject } from '@angular/core';
import { HttpClient, HttpParams } from '@angular/common/http';
import { firstValueFrom } from 'rxjs';
import {
  ChatMeta,
  ContainerReadinessStatus,
  SaveThinkStateConfigRequest,
  SpaceInfo,
  SpaceSettings,
  SpaceShortcutsCatalog,
  ThinkStateScaffoldPreview,
} from '@org/llm-domain-thinkspace';
import { SpaceRestFacade } from '@org/llm-facade-thinkspace';

@Injectable({ providedIn: 'root' })
export class ThinkspaceApiService {
  private httpClient = inject(HttpClient);

  public async getSpaces(): Promise<SpaceInfo[]> {
    const raw = await firstValueFrom(this.httpClient.get<unknown>('/api/spaces'));
    return SpaceRestFacade.parseSpaces(raw);
  }

  public async getChats(spaceId: string): Promise<ChatMeta[]> {
    const raw = await firstValueFrom(
      this.httpClient.get<unknown>(`/api/spaces/${encodeURIComponent(spaceId)}/chats`)
    );
    return SpaceRestFacade.parseChatList(raw);
  }

  public async createChat(spaceId: string, name: string): Promise<ChatMeta> {
    const body = SpaceRestFacade.buildCreateChatBody(name);
    const raw = await firstValueFrom(
      this.httpClient.post<unknown>(`/api/spaces/${encodeURIComponent(spaceId)}/chats`, body)
    );
    return SpaceRestFacade.parseChatMeta(raw);
  }

  public async getSpaceSettings(spaceId: string): Promise<SpaceSettings> {
    const raw = await firstValueFrom(
      this.httpClient.get<unknown>(`/api/spaces/${encodeURIComponent(spaceId)}/settings`)
    );
    return SpaceRestFacade.parseSpaceSettings(raw);
  }

  public async updateSpaceSettings(
    spaceId: string,
    settings: SpaceSettings
  ): Promise<SpaceSettings> {
    const raw = await firstValueFrom(
      this.httpClient.put<unknown>(
        `/api/spaces/${encodeURIComponent(spaceId)}/settings`,
        SpaceRestFacade.buildSpaceSettingsBody(settings)
      )
    );
    return SpaceRestFacade.parseSpaceSettings(raw);
  }

  public async getShortcuts(
    spaceId: string,
    options?: { chatId?: string | null; thinkState?: string }
  ): Promise<SpaceShortcutsCatalog> {
    let params = new HttpParams();
    if (options?.chatId) {
      params = params.set('chat_id', options.chatId);
    }
    if (options?.thinkState) {
      params = params.set('think_state', options.thinkState);
    }

    const raw = await firstValueFrom(
      this.httpClient.get<unknown>(
        `/api/spaces/${encodeURIComponent(spaceId)}/shortcuts`,
        { params }
      )
    );
    return SpaceRestFacade.parseSpaceShortcuts(raw);
  }

  public async getScaffoldPreview(
    spaceId: string,
    thinkState: string
  ): Promise<ThinkStateScaffoldPreview> {
    const raw = await firstValueFrom(
      this.httpClient.get<unknown>(
        `/api/spaces/${encodeURIComponent(spaceId)}/scaffold/${encodeURIComponent(thinkState)}`
      )
    );
    return SpaceRestFacade.parseScaffoldPreview(raw);
  }

  public async saveScaffoldConfig(
    spaceId: string,
    thinkState: string,
    req: SaveThinkStateConfigRequest
  ): Promise<ThinkStateScaffoldPreview> {
    const raw = await firstValueFrom(
      this.httpClient.put<unknown>(
        `/api/spaces/${encodeURIComponent(spaceId)}/scaffold/${encodeURIComponent(thinkState)}`,
        SpaceRestFacade.buildSaveThinkStateConfigBody(req)
      )
    );
    return SpaceRestFacade.parseScaffoldPreview(raw);
  }

  public async checkContainerReadiness(
    spaceId: string,
    thinkState: string
  ): Promise<ContainerReadinessStatus> {
    const raw = await firstValueFrom(
      this.httpClient.post<unknown>(
        `/api/spaces/${encodeURIComponent(spaceId)}/scaffold/${encodeURIComponent(
          thinkState
        )}/readiness`,
        {}
      )
    );
    return SpaceRestFacade.parseContainerReadiness(raw);
  }
}