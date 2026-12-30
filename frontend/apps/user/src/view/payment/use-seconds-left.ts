import { useEffect, useReducer } from 'react';

export function useSecondsLeft(deadline?: number) {
  const [, tick] = useReducer((n: number) => n + 1, 0);
  const remaining = deadline ? Math.max(0, deadline - Date.now()) : 0;
  useEffect(() => {
    if (!remaining) return;
    const timer = window.setTimeout(tick, Math.min(remaining, 1000));
    document.addEventListener('visibilitychange', tick);
    return () => { clearTimeout(timer); document.removeEventListener('visibilitychange', tick); };
  }, [remaining]);
  return Math.ceil(remaining / 1000);
}
