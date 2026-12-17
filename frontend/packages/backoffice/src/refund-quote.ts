import { useEffect, useState } from 'react';

export function useQuoteExpiry(expiresAt?: number) {
  const [expiredAt, setExpiredAt] = useState<number>();
  useEffect(() => {
    if (!expiresAt) return;
    const id = setTimeout(() => setExpiredAt(expiresAt), Math.max(0, expiresAt - Date.now()));
    return () => clearTimeout(id);
  }, [expiresAt]);
  return expiresAt !== undefined && (expiresAt === expiredAt || expiresAt <= Date.now());
}
