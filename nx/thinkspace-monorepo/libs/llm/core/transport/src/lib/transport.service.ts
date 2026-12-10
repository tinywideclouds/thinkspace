import { Injectable, signal } from '@angular/core';
import { webSocket, WebSocketSubject } from 'rxjs/webSocket';
import { Observable } from 'rxjs';
import { WSEvent, WSEventSchema } from '@org/llm-core-protos';
import { create, fromJson, toJsonString } from '@bufbuild/protobuf';

@Injectable({ providedIn: 'root' })
export class TransportService {
  private socket$: WebSocketSubject<WSEvent> | null = null;
  private currentUrl: string | null = null;
  private readonly _connected = signal<boolean>(false);

  /** Reactive signal reflecting the underlying WebSocket open/closed state. */
  public readonly connected = this._connected.asReadonly();

  /**
   * Establishes a WebSocket connection and returns an Observable of strictly typed WSEvent protos.
   * If called with a new URL while an existing socket is open, cleanly closes the previous connection first.
   */
  public connect(url: string): Observable<WSEvent> {
    if (this.socket$ && !this.socket$.closed && this.currentUrl !== url) {
      this.disconnect();
    }
    
    if (!this.socket$ || this.socket$.closed) {
      this.currentUrl = url;
      this.socket$ = webSocket<WSEvent>({
        url,
        deserializer: (e: MessageEvent) => {
          try {
            const parsed = JSON.parse(String(e.data));
            return fromJson(WSEventSchema, parsed, {
              ignoreUnknownFields: true,
            });
          } catch (err) {
            console.error('[TransportService] Deserialization error; dropping malformed frame:', err);
            return create(WSEventSchema);
          }
        },
        serializer: (value: WSEvent) => toJsonString(WSEventSchema, value),
        openObserver: {
          next: () => {
            this._connected.set(true);
          },
        },
        closeObserver: {
          next: () => {
            this._connected.set(false);
          },
        },
      });
    }
    return this.socket$.asObservable();
  }

  /**
   * Pushes a WSEvent through the active WebSocket connection.
   */
  public send(message: WSEvent): void {
    if (this.socket$ && !this.socket$.closed) {
      this.socket$.next(message);
    } else {
      console.error('[TransportService] Cannot send message: WebSocket is not open.');
    }
  }

  /**
   * Completes the RxJS subject, closing the underlying WebSocket connection.
   */
  public disconnect(): void {
    if (this.socket$) {
      this.socket$.complete();
      this.socket$ = null;
    }
    this.currentUrl = null;
    this._connected.set(false);
  }
}