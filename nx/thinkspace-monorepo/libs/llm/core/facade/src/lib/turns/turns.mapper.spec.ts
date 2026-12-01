import { describe, it, expect } from 'vitest';
import { EscalationFlow as ProtoEscalationFlow } from '@org/llm-core-protos';
import { buildSubmitPromptEvent, mapEscalationFlowFromProto } from './turns.mapper';
import {
  EscalationFlow,
  parseShortcutEscalationFlow,
  resolveTargetFlowName,
} from './turns.models';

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

  it('should normalize shortcut flow strings and arbitrary registry targetFlow IDs', () => {
    expect(parseShortcutEscalationFlow('auto')).toBe(EscalationFlow.AUTO);
    expect(parseShortcutEscalationFlow('fanout')).toBe(EscalationFlow.FANOUT);
    expect(parseShortcutEscalationFlow('guided_epic')).toBe(EscalationFlow.GUIDED_EPIC);
    expect(parseShortcutEscalationFlow('guided')).toBe(EscalationFlow.GUIDED_EPIC);
    expect(parseShortcutEscalationFlow('epic')).toBe(EscalationFlow.EPIC);
    expect(parseShortcutEscalationFlow('unknown')).toBe(EscalationFlow.UNSPECIFIED);
    expect(parseShortcutEscalationFlow(undefined)).toBe(EscalationFlow.UNSPECIFIED);

    expect(resolveTargetFlowName('auto')).toBe('');
    expect(resolveTargetFlowName('guided')).toBe('guided_epic');
    expect(resolveTargetFlowName('audit_race')).toBe('audit_race');
    expect(resolveTargetFlowName(undefined, EscalationFlow.EPIC)).toBe('epic');
  });

  it('should build SubmitPrompt WSEvent with defaults, enum overrides, and custom targetFlow overrides', () => {
    const basic = buildSubmitPromptEvent('Hello', 'golang', 'chat-1');
    expect(basic.payload.case).toBe('submitPrompt');
    if (basic.payload.case === 'submitPrompt') {
      expect(basic.payload.value.text).toBe('Hello');
      expect(basic.payload.value.spaceId).toBe('golang');
      expect(basic.payload.value.chatId).toBe('chat-1');
      expect(basic.payload.value.flowOverride).toBe(ProtoEscalationFlow.UNSPECIFIED);
      expect(basic.payload.value.targetFlow).toBe('');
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
      expect(overridden.payload.value.targetFlow).toBe('guided_epic');
      expect(overridden.payload.value.roleOverride).toBe('manager');
      expect(overridden.payload.value.additionalContext).toBe('Focus on turn package');
    }

    const customFlow = buildSubmitPromptEvent('Check concurrency', 'golang', 'chat-1', {
      targetFlow: 'audit_race',
    });
    expect(customFlow.payload.case).toBe('submitPrompt');
    if (customFlow.payload.case === 'submitPrompt') {
      expect(customFlow.payload.value.flowOverride).toBe(ProtoEscalationFlow.UNSPECIFIED);
      expect(customFlow.payload.value.targetFlow).toBe('audit_race');
    }
  });
});