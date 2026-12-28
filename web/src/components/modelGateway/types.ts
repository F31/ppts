import type { GatewayKind, GatewayOptions } from '../../api';

export type GatewayFormState = {
  kind: GatewayKind;
  name: string;
  provider: string;
  baseUrl: string;
  apiKey: string;
  model: string;
  visionModel: string;
  voice: string;
  options: GatewayOptions;
  isDefault: boolean;
  enabled: boolean;
};
