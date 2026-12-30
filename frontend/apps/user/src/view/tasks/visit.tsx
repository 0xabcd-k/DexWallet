import { createContext, useContext, useState, type ReactNode } from 'react';
import type { ClaimPreviewData } from '@dexwallet/api-contract/platform';
import { safeReturn } from '../../app/navigation';
import { useAuth } from '../../auth/context';

export function taskSource(state: unknown) {
  const from = safeReturn(state);
  if (from === '/rewards' || from === '/tasks' || /^\/tasks\?before=0\d{16,19}$/.test(from)) return from;
}

interface Visit {
  generation: string;
  preview: ClaimPreviewData;
}

// Remember only the last personal task in this app session. Never keep a check result or consent.
interface TaskReturn {
  last: Visit | undefined;
  update: (visit?: Visit) => void;
}
const ReturnContext = createContext<TaskReturn | undefined>(undefined);
export function TaskVisits({ children }: { children: ReactNode }) {
  const [last, update] = useState<Visit>();
  return <ReturnContext.Provider value={{ last, update }}>{children}</ReturnContext.Provider>;
}

export function useTaskVisit(preview?: ClaimPreviewData) {
  const { session } = useAuth();
  const visit = useContext(ReturnContext);
  const previous = visit?.last?.generation === session.generation ? visit.last.preview : undefined;
  const canResume = !!previous && preview?.mode === 'self' && preview.task.idx === previous.task.idx &&
    preview.taskRevision === previous.taskRevision && preview.identityRevision === previous.identityRevision &&
    preview.participantStage === previous.participantStage && preview.task.eligibility === 'eligible';
  return {
    canResume,
    remember() {
      if (preview?.mode === 'self') visit?.update({ generation: session.generation, preview });
    },
    forget() {
      if (canResume) visit?.update();
    },
  };
}
