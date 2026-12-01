import { CUSTOM_ELEMENTS_SCHEMA, signal, WritableSignal } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ChatContainerComponent } from '@org/llm-feature-chat';
import { ChatConnectionService } from '@org/llm-state-chat';
import { describe, beforeEach, it, expect, vi, Mock } from 'vitest';
import { AppComponent } from './app';

interface MockConnectionService {
  connected: WritableSignal<boolean>;
  connect: Mock<(url: string) => void>;
}

describe('AppComponent', () => {
  let component: AppComponent;
  let fixture: ComponentFixture<AppComponent>;
  let mockConnectionService: MockConnectionService;

  beforeEach(async () => {
    mockConnectionService = {
      connected: signal(false),
      connect: vi.fn(),
    };

    await TestBed.configureTestingModule({
      imports: [AppComponent],
      providers: [
        { provide: ChatConnectionService, useValue: mockConnectionService },
      ],
    })
      .overrideComponent(AppComponent, {
        remove: { imports: [ChatContainerComponent] },
        add: { schemas: [CUSTOM_ELEMENTS_SCHEMA] },
      })
      .compileComponents();

    fixture = TestBed.createComponent(AppComponent);
    component = fixture.componentInstance;
  });

  it('should create the app', () => {
    expect(component).toBeTruthy();
  });

  it('should connect to the websocket after next render', async () => {
    fixture.detectChanges();
    await fixture.whenStable();
    expect(mockConnectionService.connect).toHaveBeenCalledWith('ws://localhost:8080/ws');
  });
});