import { TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { describe, beforeEach, afterEach, it, expect } from 'vitest';
import { DEFAULT_SPACE_SETTINGS } from '@org/llm-domain-thinkspace';
import { ThinkspaceApiService } from './thinkspace-api.service';

describe('ThinkspaceApiService', () => {
  let service: ThinkspaceApiService;
  let httpMock: HttpTestingController;

  beforeEach(() => {
    TestBed.configureTestingModule({
      providers: [ThinkspaceApiService, provideHttpClient(), provideHttpClientTesting()],
    });
    service = TestBed.inject(ThinkspaceApiService);
    httpMock = TestBed.inject(HttpTestingController);
  });

  afterEach(() => {
    httpMock.verify();
  });

  it('decodes spaces, chats, settings, and shortcuts via SpaceRestFacade', async () => {
    const spacesPromise = service.getSpaces();
    httpMock.expectOne('/api/spaces').flush({
      spaces: [{ id: 'golang', name: 'Go', isConfigured: true }],
    });
    expect(await spacesPromise).toEqual([{ id: 'golang', name: 'Go', isConfigured: true }]);

    const createPromise = service.createChat('golang', '  New Thread  ');
    const postReq = httpMock.expectOne('/api/spaces/golang/chats');
    expect(postReq.request.body).toEqual({ name: 'New Thread' });
    postReq.flush({ id: 'c-1', name: 'New Thread', createdAt: '2026-12-11T10:00:00Z' });
    expect((await createPromise).id).toBe('c-1');

    const updatePromise = service.updateSpaceSettings('golang', {
      ...DEFAULT_SPACE_SETTINGS,
      guidedAutoContinueSeconds: 180,
    });
    const putReq = httpMock.expectOne('/api/spaces/golang/settings');
    putReq.flush(putReq.request.body);
    expect((await updatePromise).guidedAutoContinueSeconds).toBe(180);
  });
});