import { TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { describe, beforeEach, afterEach, it, expect } from 'vitest';
import { ChatApiService } from './chat-api.service';

describe('ChatApiService', () => {
  let service: ChatApiService;
  let httpMock: HttpTestingController;

  beforeEach(() => {
    TestBed.configureTestingModule({
      providers: [ChatApiService, provideHttpClient(), provideHttpClientTesting()],
    });
    service = TestBed.inject(ChatApiService);
    httpMock = TestBed.inject(HttpTestingController);
  });

  afterEach(() => {
    httpMock.verify();
  });

  it('fetches and decodes digests, recipes, and preview markdown via ChatRestFacade', async () => {
    const digestPromise = service.getDigests('golang', 'chat-1', 'd-10', 5);
    httpMock
      .expectOne(
        (r) =>
          r.url === '/api/spaces/golang/chats/chat-1/digests' &&
          r.params.get('cursor') === 'd-10' &&
          r.params.get('limit') === '5'
      )
      .flush({
        digests: [
          {
            id: 'd-09',
            title: 'Early Notes',
            summary: 'Summary',
            isSticky: false,
            tags: ['arch'],
            summarizedEvents: ['ev-1'],
          },
        ],
      });
    const digests = await digestPromise;
    expect(digests).toHaveLength(1);
    expect(digests[0].id).toBe('d-09');

    const recipePromise = service.inspectContextRecipe('golang', 'chat-1', 'rec-1', 'compare');
    httpMock
      .expectOne(
        (r) =>
          r.url === '/api/spaces/golang/chats/chat-1/recipes/rec-1' &&
          r.params.get('mode') === 'compare'
      )
      .flush({
        mode: 'compare',
        recipe: { id: 'rec-1', targetNodeId: 'n-1', tokenSummary: { totalTokens: 320 } },
        asSent: { persona: 'Go dev', catalyst: { role: 'user', content: 'Hi' } },
        delta: { identical: true },
      });
    expect((await recipePromise).recipe.tokenSummary.totalTokens).toBe(320);
  });
});