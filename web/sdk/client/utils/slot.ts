import type { ReactNode } from 'react';

export function isSlotDefault(node: ReactNode): node is undefined | boolean {
  return node === undefined || typeof node === 'boolean';
}
