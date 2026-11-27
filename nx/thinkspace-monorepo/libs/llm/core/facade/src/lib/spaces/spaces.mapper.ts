import { AvailableSpaces } from '@org/llm-core-protos';
import { SpaceInfo } from './spaces.models';

export function mapAvailableSpaces(payload: AvailableSpaces): SpaceInfo[] {
  return payload.spaces.map((space) => ({
    id: space.id,
    name: space.name,
    isConfigured: space.isConfigured,
  }));
}