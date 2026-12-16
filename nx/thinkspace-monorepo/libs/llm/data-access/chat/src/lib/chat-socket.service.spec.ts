import { TestBed } from '@angular/core/testing';
import { signal } from '@angular/core';
import { Subject, firstValueFrom } from 'rxjs';
import { take } from 'rxjs/operators';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { create } from '@bufbuild/protobuf';
import { WSEvent, WSEventSchema } from '@org/llm-core-protos';
import { TransportService } from '@org/llm-core-transport';
import { DelegationStrategy } from '@org/llm-domain-chat';
import { ChatSocketService } from './chat-socket.service';

describe('ChatSocketService', () => {
  let service: ChatSocketService;
  let protoStream$: Subject<WSEvent>;
  let sendSpy: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    protoStream$ = new Subject<WSEvent>();
    sendSpy = vi.fn();

    TestBed.configureTestingModule({
      providers: [
        ChatSocketService,
        {
          provide: TransportService,
          useValue: {
            connected: signal(true),
            connect: vi.fn(() => protoStream$.asObservable()),
            disconnect: vi.fn(),
            send: sendSpy,
          },
        },
      ],
    });

    service = TestBed.inject(ChatSocketService);
  });

  it('filters empty WSEvents, maps valid frames to AppEvent, and encodes outbound commands including flowRecoveryDecision', async () => {
    const nextEvent = firstValueFrom(service.connect('ws://localhost:8080/ws').pipe(take(1)));

    protoStream$.next(create(WSEventSchema));
    protoStream$.next(
      create(WSEventSchema, {
        payload: { case: 'chatStream', value: { nodeId: 'n-1', text: 'hello' } },
      })
    );

    expect(await nextEvent).toEqual({
      type: 'chat_stream',
      nodeId: 'n-1',
      text: 'hello',
    });

    service.selectStrategy(DelegationStrategy.CHALLENGE, false, 'ephemeral');
    expect(sendSpy).toHaveBeenCalledTimes(1);
    const sentProto = sendSpy.mock.calls[0][0] as WSEvent;
    expect(sentProto.payload.case).toBe('selectStrategy');

    service.parkAside('golang', 'chat-1', 'aside-0195');
    const parkedProto = sendSpy.mock.calls[1][0] as WSEvent;
    expect(parkedProto.payload.case).toBe('parkAside');

    service.submitFlowRecoveryDecision({
      action: 'retry',
      guidance: 'Quota restored',
    });
    const recoveryProto = sendSpy.mock.calls[2][0] as WSEvent;
    expect(recoveryProto.payload.case).toBe('flowRecoveryDecision');
  });
});