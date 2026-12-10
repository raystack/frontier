import type { Plan } from '@raystack/proton/frontier';
import type { PlanActionKind } from '~/shared/types';

export interface PlanActionButtonContext {
  kind: PlanActionKind;
  plan: Plan;
  onClick: () => void;
}
