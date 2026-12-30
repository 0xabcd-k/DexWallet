import { createContext, type Dispatch, type SetStateAction } from 'react';

export const PaymentDepth = createContext<Dispatch<SetStateAction<number>> | null>(null);

// Confirmation and wallet selection can be nested within the same route.
export function paymentBackButton() {
  const buttons = document.querySelectorAll<HTMLButtonElement>('[data-payment-back]');
  return buttons[buttons.length - 1];
}
