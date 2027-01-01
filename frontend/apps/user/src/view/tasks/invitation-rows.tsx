import { useEffect, useState } from 'react';
import { Link } from 'react-router';
import { useTranslation } from '@dexwallet/i18n';
import type { ReferralFriendsData } from '@dexwallet/api-contract/platform';
import { getReferralFriends } from '../../api/task-rewards';
import { Failure } from '../../auth/context';
import { Avatar } from './avatar';
import { useTaskOrigin } from './stage';

// The list's Back action restores its cursor. The overview button returns to the original task or rewards entry.
export function useInvitationOrigin() {
  const origin = useTaskOrigin();
  const invitationEntry = origin.from === '/invitations' ? origin.taskParent : origin.taskParent?.invitationEntry;
  return { ...origin, invitationEntry };
}

export function InvitationTime({ at, compact, bound }: { at: string; compact?: boolean; bound?: boolean }) {
  const { t, i18n } = useTranslation();
  const date = new Date(at);
  const iso = date.toISOString();
  const day = compact ? iso.slice(5, 10).replace('-', '/') : new Intl.DateTimeFormat(i18n.resolvedLanguage, {
    month: 'short', day: 'numeric', timeZone: 'UTC',
    ...(date.getUTCFullYear() !== new Date().getUTCFullYear() && { year: 'numeric' }),
  }).format(date);
  return <time dateTime={at} title={iso}>
    {bound ? t('inviteBoundAt', { date: day }) : `${day} ${iso.slice(11, 16)} UTC`}
  </time>;
}

export function FriendList({ before, page, pick }: {
  before: string; page: (cursor: string) => void; pick?: (id: string) => void;
}) {
  const { t } = useTranslation();
  const origin = useInvitationOrigin();
  const [data, setData] = useState<ReferralFriendsData>();
  const [error, setError] = useState<unknown>();
  const [revision, setRevision] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    setError(undefined);
    void getReferralFriends(before, controller.signal).then(
      result => { if (!controller.signal.aborted) setData(result); },
      failure => { if (!controller.signal.aborted) setError(failure); },
    );
    return () => controller.abort();
  }, [before, revision]);

  return <>
    <div className={pick ? 'invite-options' : 'invite-friends'}>
      {pick && <button className="task-text" onClick={() => pick('')}>{t('inviteEveryone')}</button>}
      {data?.items.map(({ userIdx, nickname, boundAt }) => pick
        ? <button key={userIdx} className="task-text" onClick={() => pick(userIdx)}>
            <bdi>{nickname || t('defaultNickname')}</bdi><small>{userIdx}</small>
          </button>
        : <Link className="invite-card" key={userIdx} to={`/invitations?tab=earnings&friendIdx=${userIdx}`} state={origin}>
            <Avatar name={nickname || userIdx} url={undefined} />
            <div><h3><bdi>{nickname || t('defaultNickname')}</bdi></h3><small>{t('inviteId', { id: userIdx })}</small></div>
            <InvitationTime at={boundAt} bound />
          </Link>)}
      {data?.items.length === 0 && <p role="status">{t('inviteNoFriends')}</p>}
      {!data && error === undefined && <p role="status">{t('common:loading')}</p>}
      {error !== undefined && <>
        <Failure error={error} />
        <button className="task-text" onClick={() => setRevision(n => n + 1)}>{t('common:retry')}</button>
      </>}
    </div>
    {(before || data?.nextCursor) && <nav className="invite-pages">
      {before && <button className="task-text" onClick={() => page('')}>{t('taskFirst')}</button>}
      {data?.nextCursor && <button className="task-text" onClick={() => page(data.nextCursor!)}>{t('taskNext')}</button>}
    </nav>}
  </>;
}
