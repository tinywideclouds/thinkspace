import { TestBed } from '@angular/core/testing';
import { TransportService } from './transport.service';
import { create } from '@bufbuild/protobuf';
import { WSEventSchema } from '@org/llm-core-protos';
import { take } from 'rxjs/operators';
import { firstValueFrom, Subscription } from 'rxjs';
import { describe, beforeEach, afterEach, it, expect, vi, Mock } from 'vitest';

interface MockWebSocket {
  send: Mock;
  close: Mock;
  readyState: 0 | 1 | 2 | 3;
  onmessage: ((ev: any) => any) | null;
  onopen: ((ev: any) => any) | null;
  onclose: ((ev: any) => any) | null;
  onerror: ((ev: any) => any) | null;
}

describe('TransportService', () => {
  let service: TransportService;
  let mockWebSocketInstance: MockWebSocket;
  let sub: Subscription | null = null;

  beforeEach(() => {
    mockWebSocketInstance = {
      send: vi.fn(),
      close: vi.fn(),
      readyState: 1,
      onmessage: null,
      onopen: null,
      onclose: null,
      onerror: null,
    };

    class DummyWebSocket {
      constructor() {
        return mockWebSocketInstance;
      }
    }

    vi.stubGlobal('WebSocket', DummyWebSocket);

    TestBed.configureTestingModule({
      providers: [TransportService],
    });
    service = TestBed.inject(TransportService);
  });

  afterEach(() => {
    if (sub) {
      sub.unsubscribe();
      sub = null;
    }
    vi.unstubAllGlobals();
    service.disconnect();
  });

  it('should be created', () => {
    expect(service).toBeTruthy();
  });

  it('should deserialize inbound JSON to a WSEvent proto', async () => {
    const eventPromise = firstValueFrom(
      service.connect('ws://localhost:8080/ws').pipe(take(1))
    );

    if (mockWebSocketInstance.onopen) {
      mockWebSocketInstance.onopen({ type: 'open' });
    }

    if (mockWebSocketInstance.onmessage) {
      mockWebSocketInstance.onmessage({
        data: JSON.stringify({
          chatStream: { text: 'Inbound test' },
        }),
      });
    } else {
      throw new Error('RxJS did not attach a message listener (onmessage) to the WebSocket');
    }

    const event = await eventPromise;
    expect(event.payload.case).toBe('chatStream');
    if (event.payload.case === 'chatStream') {
      expect(event.payload.value.text).toBe('Inbound test');
    }
  });

  it('tolerates unknown additive fields on inbound requestReview frames without tearing down the WebSocket', async () => {
    const eventPromise = firstValueFrom(
      service.connect('ws://localhost:8080/ws').pipe(take(1))
    );

    mockWebSocketInstance.onopen?.({ type: 'open' });
    mockWebSocketInstance.onmessage?.({
      data: JSON.stringify({
        requestReview: {
          branch: 'candidate/cand-shuruppak',
          prompt: 'Select a candidate branch to merge into the timeline, or reject all.',
          futureServerField: 'ignored-safely',
          candidates: [
            {
              candidateId: 'cand-shuruppak',
              branchRef: 'candidate/cand-shuruppak',
              agentId: 'agent-1',
              passed: true,
              files: [
                {
                  path: 'sumerian/Illa/Shuruppak/part-1.md',
                  oldPath: 'sumerian/draft.md',
                  status: 'renamed',
                  additions: 140,
                  deletions: 0,
                  unknownFileMetric: 42,
                },
              ],
            },
          ],
        },
      }),
    });

    const event = await eventPromise;
    expect(event.payload.case).toBe('requestReview');
    if (event.payload.case === 'requestReview') {
      expect(event.payload.value.branch).toBe('candidate/cand-shuruppak');
      expect(event.payload.value.candidates).toHaveLength(1);
      expect(event.payload.value.candidates[0].files[0].oldPath).toBe('sumerian/draft.md');
    }
    expect(mockWebSocketInstance.close).not.toHaveBeenCalled();
  });

  it('should serialize outbound WSEvent proto to JSON', () => {
    sub = service.connect('ws://localhost:8080/ws').subscribe();

    if (mockWebSocketInstance.onopen) {
      mockWebSocketInstance.onopen({ type: 'open' });
    }

    const proto = create(WSEventSchema, {
      payload: {
        case: 'submitPrompt',
        value: { text: 'Outbound test', spaceId: 'golang' },
      },
    });

    service.send(proto);

    expect(mockWebSocketInstance.send).toHaveBeenCalledWith(
      JSON.stringify({
        submitPrompt: { text: 'Outbound test', spaceId: 'golang' },
      })
    );
  });

  it('should close the socket on disconnect', () => {
    sub = service.connect('ws://localhost:8080/ws').subscribe();

    if (mockWebSocketInstance.onopen) {
      mockWebSocketInstance.onopen({ type: 'open' });
    }

    service.disconnect();

    expect(mockWebSocketInstance.close).toHaveBeenCalled();
  });
});