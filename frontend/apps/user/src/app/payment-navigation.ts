import { createContext, useContext, useLayoutEffect, type Dispatch, type SetStateAction } from 'react';

export const OverlayDepth = createContext<Dispatch<SetStateAction<number>> | null>(null);

// React Router supports one blocker. Only install it while an overlay is open.
export function useOverlayBack(open = true) {
  const depth = useContext(OverlayDepth);
  useLayoutEffect(() => {
    if (!depth || !open) return;
    depth(n => n + 1);
    return () => depth(n => n - 1);
  }, [depth, open]);
}

// Confirmation and wallet selection can be nested within the same route.
export function paymentBackButton() {
  const buttons = document.querySelectorAll<HTMLButtonElement>('[data-payment-back]');
  return buttons[buttons.length - 1];
}

export function overlayBackButton() {
  return document.querySelector<HTMLButtonElement>('[data-support-close]') ?? paymentBackButton()
    ?? document.querySelector<HTMLButtonElement>('[data-stage-back]');
}
