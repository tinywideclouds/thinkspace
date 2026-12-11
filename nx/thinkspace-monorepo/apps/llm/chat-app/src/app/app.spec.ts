import { CUSTOM_ELEMENTS_SCHEMA, signal, WritableSignal } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ThinkspaceShellComponent } from '@org/llm-feature-thinkspace';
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
        remove: { imports: [ThinkspaceShellComponent] },
        add: { schemas: [CUSTOM_ELEMENTS_SCHEMA] },
      })
      .compileComponents();

    fixture = TestBed.createComponent(AppComponent);
    component = fixture.componentInstance;
  });

  it('creates the app shell', () => {
    expect(component).toBeTruthy();
  });

  it('connects to the websocket after next render', async () => {
    fixture.detectChanges();
    await fixture.whenStable();
    expect(mockConnectionService.connect).toHaveBeenCalledWith('ws://localhost:8080/ws');
  });
});