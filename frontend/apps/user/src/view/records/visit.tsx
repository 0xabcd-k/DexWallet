import { createContext, useContext, useLayoutEffect, useRef, useState, type ReactNode, type MutableRefObject } from 'react';
import { useLocation } from 'react-router';
import type { AccountEntriesData, BusinessRecordsData } from '@dexwallet/api-contract/platform';
import { useAuth } from '../../auth/context';

interface Visit {
  generation: string;
  list: string;
  detail: string;
  page: AccountEntriesData | BusinessRecordsData;
  top: number;
}

const VisitContext = createContext<MutableRefObject<Visit | undefined> | null>(null);

// One return trip only. Keep ledger rows out of URLs, browser history state and durable storage.
export function RecordVisits({ children }: { children: ReactNode }) {
  const visit = useRef<Visit>(undefined);
  const { session } = useAuth();
  const location = useLocation();
  useLayoutEffect(() => {
    const saved = visit.current;
    if (!saved) return;
    if (saved.generation !== session.generation || saved.detail !== location.pathname) visit.current = undefined;
    else window.scrollTo(0, 0);
  }, [location, session.generation]);
  return <VisitContext.Provider value={visit}>{children}</VisitContext.Provider>;
}

export function useRecordReturn() {
  const visit = useContext(VisitContext);
  const { session: { generation } } = useAuth();
  const location = useLocation();
  const list = location.pathname + location.search;
  const [restored] = useState(() => {
    // The home button starts a fresh overview. Only Back restores the previous statement.
    if (location.state?.home) return undefined;
    const saved = visit?.current;
    return saved?.generation === generation && saved.list === list ? saved : undefined;
  });
  useLayoutEffect(() => {
    if (restored) window.scrollTo(0, restored.top);
  }, [restored]);
  return {
    restored: restored?.page,
    remember(detail: string, page: AccountEntriesData | BusinessRecordsData) {
      if (visit) visit.current = { generation, list, detail, page, top: window.scrollY };
    },
  };
}
