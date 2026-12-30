import { createContext, useContext } from 'react';

// Changing payment method must not discard an order write whose receipt is unknown.
type OrderWrite = (request: () => Promise<void>) => Promise<void>;
export const CheckoutWrite = createContext<OrderWrite>(request => request());
export function useCheckoutWrite() { return useContext(CheckoutWrite); }
