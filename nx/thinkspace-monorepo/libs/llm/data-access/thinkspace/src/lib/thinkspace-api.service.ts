import { Injectable, inject } from '@angular/core';
import { HttpClient, HttpParams } from '@angular/common/http';
import { firstValueFrom } from 'rxjs';
import {
  AppConfig,
  ApplyStrategyInput,
  ApplyStrategyResult,
  ChatMeta,
  ContainerReadinessStatus,
  CreateChatInput,
  CreateSpaceInput,
  SaveThinkStateConfigRequest,
  SpaceInfo,
  SpaceModelsCatalog,
  SpaceSettings,
  SpaceShortcutsCatalog,
  SpaceStrategiesCatalog,
  ThinkStateScaffoldSpec,
} from '@org/llm-domain-thinkspace';
import { SpaceRestFacade } from '@org/llm-facade-thinkspace';

@Injectable({ providedIn: 'root' })
export class ThinkspaceApiService {
  private httpClient = inject(HttpClient);

  public async getAppConfig(): Promise<AppConfig> {
    const raw = await firstValueFrom(this.httpClient.get<unknown>('/api/config'));
    return SpaceRestFacade.parseAppConfig(raw);
  }

  public async getSpaces(): Promise<SpaceInfo[]> {
    const raw = await firstValueFrom(this.httpClient.get<unknown>('/api/spaces'));
    return SpaceRestFacade.parseSpaces(raw);
  }

  public async createSpace(input: CreateSpaceInput): Promise<SpaceInfo> {
    const body = SpaceRestFacade.buildCreateSpaceBody(input);
    const raw = await firstValueFrom(this.httpClient.post<unknown>('/api/spaces', body));
    return SpaceRestFacade.parseSpaceInfo(raw);
  }

  public async getChats(spaceId: string): Promise<ChatMeta[]> {
    const raw = await firstValueFrom(
      this.httpClient.get<unknown>(`/api/spaces/${encodeURIComponent(spaceId)}/chats`)
    );
    return SpaceRestFacade.parseChatList(raw);
  }

  public async createChat(
    spaceId: string,
    input: string | CreateChatInput
  ): Promise<ChatMeta> {
    const body = SpaceRestFacade.buildCreateChatBody(input);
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

  public async getSpaceModels(spaceId: string): Promise<SpaceModelsCatalog> {
    const raw = await firstValueFrom(
      this.httpClient.get<unknown>(`/api/spaces/${encodeURIComponent(spaceId)}/models`)
    );
    return SpaceRestFacade.parseSpaceModels(raw);
  }

  public async getShortcuts(
    spaceId: string,
    options?: { chatId?: string | null; thinkState?: string; sourceRoot?: string }
  ): Promise<SpaceShortcutsCatalog> {
    let params = new HttpParams();
    if (options?.chatId) {
      params = params.set('chat_id', options.chatId);
    }
    if (options?.thinkState) {
      params = params.set('think_state', options.thinkState);
    }
    if (options?.sourceRoot) {
      params = params.set('root', options.sourceRoot);
    }

    const raw = await firstValueFrom(
      this.httpClient.get<unknown>(
        `/api/spaces/${encodeURIComponent(spaceId)}/shortcuts`,
        { params }
      )
    );
    return SpaceRestFacade.parseSpaceShortcuts(raw);
  }

  public async getScaffoldSpec(
    spaceId: string,
    thinkState: string,
    sourceRoot?: string
  ): Promise<ThinkStateScaffoldSpec> {
    let params = new HttpParams();
    if (sourceRoot?.trim()) {
      params = params.set('root', sourceRoot.trim());
    }
    const raw = await firstValueFrom(
      this.httpClient.get<unknown>(
        `/api/spaces/${encodeURIComponent(spaceId)}/scaffold/${encodeURIComponent(thinkState)}`,
        { params }
      )
    );
    return SpaceRestFacade.parseScaffoldSpec(raw);
  }

  public async saveScaffoldConfig(
    spaceId: string,
    thinkState: string,
    req: SaveThinkStateConfigRequest
  ): Promise<ThinkStateScaffoldSpec> {
    let params = new HttpParams();
    if (req.sourceRoot?.trim()) {
      params = params.set('root', req.sourceRoot.trim());
    }
    const raw = await firstValueFrom(
      this.httpClient.put<unknown>(
        `/api/spaces/${encodeURIComponent(spaceId)}/scaffold/${encodeURIComponent(thinkState)}`,
        SpaceRestFacade.buildSaveThinkStateConfigBody(req),
        { params }
      )
    );
    return SpaceRestFacade.parseScaffoldSpec(raw);
  }

  public async checkContainerReadiness(
    spaceId: string,
    thinkState: string,
    sourceRoot?: string
  ): Promise<ContainerReadinessStatus> {
    let params = new HttpParams();
    if (sourceRoot?.trim()) {
      params = params.set('root', sourceRoot.trim());
    }
    const raw = await firstValueFrom(
      this.httpClient.post<unknown>(
        `/api/spaces/${encodeURIComponent(spaceId)}/scaffold/${encodeURIComponent(
          thinkState
        )}/readiness`,
        {},
        { params }
      )
    );
    return SpaceRestFacade.parseContainerReadiness(raw);
  }

  public async getStrategies(
    spaceId: string,
    chatId?: string | null
  ): Promise<SpaceStrategiesCatalog> {
    let params = new HttpParams();
    if (chatId?.trim()) {
      params = params.set('chat_id', chatId.trim());
    }
    const raw = await firstValueFrom(
      this.httpClient.get<unknown>(
        `/api/spaces/${encodeURIComponent(spaceId)}/strategies`,
        { params }
      )
    );
    return SpaceRestFacade.parseSpaceStrategies(raw);
  }

  public async applyStrategy(
    spaceId: string,
    input: ApplyStrategyInput
  ): Promise<ApplyStrategyResult> {
    const raw = await firstValueFrom(
      this.httpClient.post<unknown>(
        `/api/spaces/${encodeURIComponent(spaceId)}/strategies`,
        SpaceRestFacade.buildApplyStrategyBody(input)
      )
    );
    return SpaceRestFacade.parseApplyStrategyResponse(raw);
  }
}