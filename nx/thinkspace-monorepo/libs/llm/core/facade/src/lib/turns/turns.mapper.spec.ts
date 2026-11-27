import { describe, it, expect } from 'vitest';
import { EscalationFlow as ProtoEscalationFlow } from '@org/llm-core-protos';
import { buildSubmitPromptEvent, mapEscalationFlowFromProto } from './turns.mapper';
import { EscalationFlow, parseShortcutEscalationFlow } from './turns.models';

describe('turns.mapper', () => {
  it('should map Protobuf EscalationFlow enum values to domain EscalationFlow', () => {
    expect(mapEscalationFlowFromProto(ProtoEscalationFlow.UNSPECIFIED)).toBe(
      EscalationFlow.UNSPECIFIED
    );
    expect(mapEscalationFlowFromProto(ProtoEscalationFlow.AUTO)).toBe(EscalationFlow.AUTO);
    expect(mapEscalationFlowFromProto(ProtoEscalationFlow.FANOUT)).toBe(EscalationFlow.FANOUT);
    expect(mapEscalationFlowFromProto(ProtoEscalationFlow.GUIDED_EPIC)).toBe(
      EscalationFlow.GUIDED_EPIC
    );
    expect(mapEscalationFlowFromProto(ProtoEscalationFlow.EPIC)).toBe(EscalationFlow.EPIC);
  });

  it('should normalize shortcut flow strings via parseShortcutEscalationFlow', () => {
    expect(parseShortcutEscalationFlow('auto')).toBe(EscalationFlow.AUTO);
    expect(parseShortcutEscalationFlow('fanout')).toBe(EscalationFlow.FANOUT);
    expect(parseShortcutEscalationFlow('guided_epic')).toBe(EscalationFlow.GUIDED_EPIC);
    expect(parseShortcutEscalationFlow('guided')).toBe(EscalationFlow.GUIDED_EPIC);
    expect(parseShortcutEscalationFlow('epic')).toBe(EscalationFlow.EPIC);
    expect(parseShortcutEscalationFlow('unknown')).toBe(EscalationFlow.UNSPECIFIED);
    expect(parseShortcutEscalationFlow(undefined)).toBe(EscalationFlow.UNSPECIFIED);
  });

  it('should build SubmitPrompt WSEvent with defaults and explicit overrides', () => {
    const basic = buildSubmitPromptEvent('Hello', 'golang', 'chat-1');
    expect(basic.payload.case).toBe('submitPrompt');
    if (basic.payload.case === 'submitPrompt') {
      expect(basic.payload.value.text).toBe('Hello');
      expect(basic.payload.value.spaceId).toBe('golang');
      expect(basic.payload.value.chatId).toBe('chat-1');
      expect(basic.payload.value.flowOverride).toBe(ProtoEscalationFlow.UNSPECIFIED);
      expect(basic.payload.value.roleOverride).toBe('');
      expect(basic.payload.value.additionalContext).toBe('');
    }

    const overridden = buildSubmitPromptEvent('Audit tests', 'golang', 'chat-1', {
      flowOverride: EscalationFlow.GUIDED_EPIC,
      roleOverride: 'manager',
      additionalContext: 'Focus on turn package',
    });
    expect(overridden.payload.case).toBe('submitPrompt');
    if (overridden.payload.case === 'submitPrompt') {
      expect(overridden.payload.value.flowOverride).toBe(ProtoEscalationFlow.GUIDED_EPIC);
      expect(overridden.payload.value.roleOverride).toBe('manager');
      expect(overridden.payload.value.additionalContext).toBe('Focus on turn package');
    }
  });
});