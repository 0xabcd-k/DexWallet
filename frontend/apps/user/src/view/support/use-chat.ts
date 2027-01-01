import { useEffect, useRef, useState } from 'react';
import type { SupportHistoryData, SupportMessage, SupportSendRequest } from '@dexwallet/api-contract/platform';
import { randomToken } from '../../app/random';
import { sendToSupport, supportHistory, supportStatus } from '../../api/support';

const refreshChatMs = 5000;
const refreshBadgeMs = 20000;

function merge(current: SupportMessage[], page: SupportMessage[]) {
  const byIdx = new Map(current.map(m => [m.idx, m]));
  for (const message of page) byIdx.set(message.idx, message);
  return Array.from(byIdx.values()).sort((a, b) => a.idx - b.idx);
}

function lastSeen(key: string) {
  try { return Number(localStorage.getItem(key)) || 0; }
  catch { return 0; }
}

// The parent is keyed by the authenticated session. Drafts, failed attempts
// and history never cross accounts. Only the read position survives a reload.
export function useChat(open: boolean, owner: string | undefined, enabled: boolean) {
  const key = 'dexwallet:support:seen:' + owner;
  const [seen, setSeen] = useState(() => lastSeen(key));
  const [latest, setLatest] = useState(0);
  const [thread, setThread] = useState<SupportHistoryData>();
  const [error, setError] = useState(false);
  const [revision, setRevision] = useState(0);
  const [older, setOlder] = useState(false);
  const [draft, setDraft] = useState('');
  const [sending, setSending] = useState(false);
  const [failed, setFailed] = useState<SupportSendRequest>();
  const inFlight = useRef(false);
  const refresh = () => setRevision(value => value + 1);

  useEffect(() => {
    if (!owner || !enabled) return;
    let timer: number;
    let active: AbortController | undefined;
    async function poll() {
      window.clearTimeout(timer);
      active?.abort();
      if (document.hidden) return;
      active = new AbortController();
      const { signal } = active;
      try {
        if (open) {
          const page = await supportHistory(signal);
          if (signal.aborted) return;
          setThread(current => {
            // If a whole page arrived while away, keep the new page's cursor
            // so older messages are reachable even when there is a gap.
            if (!current?.messages.length || (page.more && page.messages[0]!.idx > current.messages.at(-1)!.idx)) return page;
            const keepCursor = current.messages[0]!.idx < (page.messages[0]?.idx ?? 0);
            return { messages: merge(current.messages, page.messages), more: keepCursor ? current.more : page.more, resolved: page.resolved };
          });
          setError(false);
        } else {
          const data = await supportStatus(signal);
          if (!signal.aborted) setLatest(data.latestReplyIdx);
        }
      } catch {
        if (open && !signal.aborted) setError(true);
      } finally {
        if (!signal.aborted) timer = window.setTimeout(poll, open ? refreshChatMs : refreshBadgeMs);
      }
    }
    void poll();
    document.addEventListener('visibilitychange', poll);
    return () => {
      active?.abort();
      window.clearTimeout(timer);
      document.removeEventListener('visibilitychange', poll);
    };
  }, [open, owner, enabled, revision]);

  function markSeen(idx: number) {
    if (!owner || idx <= seen) return;
    setSeen(idx);
    try { localStorage.setItem(key, String(Math.max(lastSeen(key), idx))); }
    catch { /* A read indicator can stay in memory if storage is unavailable. */ }
  }

  async function loadEarlier() {
    const before = thread?.messages[0]?.idx;
    if (!before || older) return;
    setOlder(true);
    try {
      const page = await supportHistory(undefined, before);
      setThread(current => current && { ...current, more: page.more, messages: merge(current.messages, page.messages) });
      setError(false);
    } catch { setError(true); }
    finally { setOlder(false); }
  }

  const content = draft.trim();
  const tooLong = Array.from(content).length > 4000;
  const canSend = !!content && !tooLong && !sending;
  async function send() {
    if (!canSend || inFlight.current) return;
    const request = failed?.content === content ? failed : { messageIdx: randomToken(), content };
    inFlight.current = true;
    setSending(true);
    try {
      const message = await sendToSupport(request);
      setThread(current => ({ messages: merge(current?.messages ?? [], [message]), more: !!current?.more, resolved: false }));
      setDraft('');
      setFailed(undefined);
      refresh();
    } catch { setFailed(request); }
    finally { setSending(false); inFlight.current = false; }
  }

  return { thread, draft, setDraft, tooLong, sending, canSend, send, failed: failed?.content === content,
    refresh, error, older, loadEarlier, markSeen, unread: latest > seen };
}
