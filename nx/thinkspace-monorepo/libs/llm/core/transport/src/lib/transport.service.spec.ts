import { TestBed } from '@angular/core/testing';
import { TransportService } from './transport.service';
import { create } from '@bufbuild/protobuf';
import { FileChangeStatus, WSEvent, WSEventSchema } from '@org/llm-core-protos';
import { take } from 'rxjs/operators';
import { firstValueFrom, Subscription } from 'rxjs';
import { describe, beforeEach, afterEach, it, expect, vi, Mock } from 'vitest';

interface MockWebSocket {
  url: string;
  send: Mock;
  close: Mock;
  readyState: 0 | 1 | 2 | 3;
  onmessage: ((ev: { data: string }) => void) | null;
  onopen: ((ev: { type: string }) => void) | null;
  onclose: ((ev: { type: string }) => void) | null;
  onerror: ((ev: unknown) => void) | null;
}

describe('TransportService', () => {
  let service: TransportService;
  let createdSockets: MockWebSocket[];
  let sub: Subscription | null = null;

  const latestSocket = (): MockWebSocket => createdSockets[createdSockets.length - 1];

  beforeEach(() => {
    createdSockets = [];

    class DummyWebSocket {
      constructor(url: string) {
        const instance: MockWebSocket = {
          url,
          send: vi.fn(),
          close: vi.fn(),
          readyState: 1,
          onmessage: null,
          onopen: null,
          onclose: null,
          onerror: null,
        };
        createdSockets.push(instance);
        return instance as unknown as DummyWebSocket;
      }
    }

    vi.stubGlobal('WebSocket', DummyWebSocket);

    TestBed.configureTestingModule({
      providers: [TransportService],
    });
    service = TestBed.inject(TransportService);
  });

  afterEach(() => {
    sub?.unsubscribe();
    sub = null;
    service.disconnect();
    vi.unstubAllGlobals();
  });

  it('tracks connected signal lifecycle across open, close, and disconnect', () => {
    expect(service.connected()).toBe(false);

    sub = service.connect('ws://localhost:8080/ws').subscribe();
    const sock = latestSocket();
    sock.onopen?.({ type: 'open' });
    expect(service.connected()).toBe(true);

    service.disconnect();
    expect(sock.close).toHaveBeenCalled();
    expect(service.connected()).toBe(false);
  });

  it('closes the previous socket when reconnecting to a different URL', () => {
    sub = service.connect('ws://localhost:8080/ws-a').subscribe();
    const firstSock = latestSocket();
    firstSock.onopen?.({ type: 'open' });

    const secondSub = service.connect('ws://localhost:8080/ws-b').subscribe();
    const secondSock = latestSocket();

    expect(createdSockets).toHaveLength(2);
    expect(firstSock.close).toHaveBeenCalled();
    expect(secondSock.url).toBe('ws://localhost:8080/ws-b');
    secondSub.unsubscribe();
  });

  it('deserializes inbound JSON to a WSEvent proto', async () => {
    const eventPromise = firstValueFrom(
      service.connect('ws://localhost:8080/ws').pipe(take(1))
    );

    const sock = latestSocket();
    sock.onopen?.({ type: 'open' });
    sock.onmessage?.({
      data: JSON.stringify({
        chatStream: { text: 'Inbound test' },
      }),
    });

    const event = await eventPromise;
    expect(event.payload.case).toBe('chatStream');
    if (event.payload.case === 'chatStream') {
      expect(event.payload.value.text).toBe('Inbound test');
    }
  });

  it('drops malformed JSON frames into an unset WSEvent without tearing down the WebSocket', async () => {
    const errorSpy = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const events: unknown[] = [];
    sub = service.connect('ws://localhost:8080/ws').subscribe((ev) => events.push(ev));

    const sock = latestSocket();
    sock.onopen?.({ type: 'open' });
    sock.onmessage?.({ data: '{corrupt-json' });
    sock.onmessage?.({ data: JSON.stringify({ chatStream: { text: 'Still alive' } }) });

    expect(errorSpy).toHaveBeenCalled();
    expect(sock.close).not.toHaveBeenCalled();
    expect(events).toHaveLength(2);
    errorSpy.mockRestore();
  });

  it('tolerates unknown additive fields on inbound requestReview frames without tearing down the WebSocket', () => {
    const events: WSEvent[] = [];
    sub = service.connect('ws://localhost:8080/ws').subscribe((ev) => events.push(ev));

    const sock = latestSocket();
    sock.onopen?.({ type: 'open' });
    sock.onmessage?.({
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
                  status: 'FILE_CHANGE_STATUS_RENAMED',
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

    expect(events).toHaveLength(1);
    const event = events[0];
    expect(event.payload.case).toBe('requestReview');
    if (event.payload.case === 'requestReview') {
      expect(event.payload.value.branch).toBe('candidate/cand-shuruppak');
      expect(event.payload.value.candidates).toHaveLength(1);
      expect(event.payload.value.candidates[0].files[0].oldPath).toBe('sumerian/draft.md');
      expect(event.payload.value.candidates[0].files[0].status).toBe(
        FileChangeStatus.RENAMED
      );
    }
    expect(sock.close).not.toHaveBeenCalled();
  });

  it('serializes outbound WSEvent proto to JSON', () => {
    sub = service.connect('ws://localhost:8080/ws').subscribe();
    const sock = latestSocket();
    sock.onopen?.({ type: 'open' });

    const proto = create(WSEventSchema, {
      payload: {
        case: 'submitPrompt',
        value: { text: 'Outbound test', spaceId: 'golang' },
      },
    });

    service.send(proto);

    expect(sock.send).toHaveBeenCalledWith(
      JSON.stringify({
        submitPrompt: { text: 'Outbound test', spaceId: 'golang' },
      })
    );
  });
});