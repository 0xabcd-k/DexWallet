import { useEffect, useState } from 'react';
import { Link, useLocation } from 'react-router';
import { Button, Input, Table } from 'antd';
import { useTranslation } from '@dexwallet/i18n';
import { decodeData } from '@dexwallet/api-client';
import type { ChangeTransactionRestrictionRequest, TransactionRestrictions, AccountEntry, AccountEntriesData, ManagedUserDetails, ManagedUserLookupRequest, ManagedUserStatusRequest } from '@dexwallet/api-contract/platform';
import { useAuth, Failure } from './auth';
import { UserLimitPlan } from './limits';
import { decodeUser } from './client';
import { utcTime } from './order-list';

type SearchBy = ManagedUserLookupRequest['by'];
const searchLabel = { idx: 'boIdx', email: 'boEmail', telegram: 'muTelegram' };
const accountKinds = ['usd_balance', 'reward_usd', 'task_points'] as const;

function UserEntries({ idx }: { idx: string }) {
  const { client } = useAuth();
  const { t } = useTranslation();
  const [kind, setKind] = useState('');
  const [cursors, setCursors] = useState<string[]>([]);
  const [revision, refresh] = useState(0);
  const [data, setData] = useState<AccountEntriesData>();
  const [error, setError] = useState<unknown>();
  const before = cursors.at(-1);
  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    const query = new URLSearchParams();
    if (kind) query.set('kind', kind);
    if (before) query.set('before', before);
    setData(undefined);
    setError(undefined);
    const suffix = query.size ? '?' + query : '';
    void client.request('/users/' + idx + '/account-entries' + suffix, decodeData<AccountEntriesData>, { signal }).then(
      value => { if (!signal.aborted) setData(value); },
      reason => { if (!signal.aborted) setError(reason); },
    );
    return () => controller.abort();
  }, [client, idx, kind, before, revision]);
  return <section className="md-orders" aria-label={t('muEntries')}>
    <div className="md-bar">
      <h2>{t('muEntries')}</h2>
      <Button disabled={!data && error === undefined} onClick={() => refresh(n => n + 1)}>{t('muReload')}</Button>
    </div>
    <div className="md-tabs">
      {['', ...accountKinds].map(k => <button key={k} aria-pressed={k === kind}
        onClick={() => { setKind(k); setCursors([]); }}>{t(k ? 'mu_' + k : 'muAll')}</button>)}
    </div>
    {error !== undefined ? <Failure error={error}/> : !data ? <p role="status">{t('common:loading')}</p> :
      <Table<AccountEntry> rowKey="idx" pagination={false} dataSource={data.entries} scroll={{ x: 870 }}
        locale={{ emptyText: t('muEmpty') }} columns={[
          { title: t('muWhen'), render: (_, r) => <>{utcTime(Date.parse(r.createdAt))}<small>{t('mu_' + r.kind)} · {t('mu_' + r.balancePart)}</small></> },
          { title: t('muBusiness'), render: (_, r) => <>{t('mu_' + r.activity)}<small>{r.businessType}{r.depositAssetId && ' · ' + r.depositAssetId}</small></> },
          { title: t('muChange'), align: 'right', render: (_, r) => <strong className={'mu-' + r.direction}>{r.direction === 'in' ? '+' : '−'}{r.amount} {r.unit}</strong> },
          { title: t('muAfter'), dataIndex: 'balanceAfter', align: 'right' },
          { title: t('muReference'), render: (_, r) => <><code>{r.businessIdx}</code><small>{t('rcVoucher')} · {r.voucherIdx}</small></> },
        ]}/>}
    {(before || data?.nextCursor) && <div className="md-actions">
      <Button disabled={!before} onClick={() => setCursors(c => c.slice(0, -1))}>{t('boPrevious')}</Button>
      <Button disabled={!data?.nextCursor} onClick={() => data?.nextCursor && setCursors(c => [...c, data.nextCursor])}>{t('boNext')}</Button>
    </div>}
  </section>;
}

function UserProfile({ user }: { user: ManagedUserDetails }) {
  const { t } = useTranslation();
  return <>
    <section className="md-orders">
      <div className="md-bar">
        <h2>{user.nickname || t('muUnnamed')} · <code>{user.idx}</code></h2>
        <strong>{t(user.status === 'active' ? 'boActive' : 'boDisabled')}</strong>
      </div>
      <dl className="mu-details">
        <div><dt>{t('boEmail')}</dt><dd>{user.email || t('muUnbound')}</dd></div>
        <div><dt>{t('muTelegram')}</dt><dd>{user.telegramId || t('muUnbound')}{user.telegramUsername && ' · @' + user.telegramUsername}</dd></div>
        <div><dt>{t('muJoined')}</dt><dd>{utcTime(user.createdAt)}</dd></div>
        <div><dt>{t('muPro')}</dt><dd>{user.proProgress} · {user.proUnlockedAt ? t('muUnlocked', { at: utcTime(user.proUnlockedAt) }) : t('muLocked')}</dd></div>
        <div><dt>{t('muTasks')}</dt><dd>{user.completedTasks}</dd></div>
        <div><dt>{t('muParent')}</dt><dd>{user.parentIdx ?
          <Link to="/users" state={{ userIdx: user.parentIdx }}>{user.parentIdx}</Link> : '—'}</dd></div>
        <div><dt>{t('muDirect')}</dt><dd>{user.directReferrals}</dd></div>
      </dl>
      {user.restrictedUntil && <p role="status">{t('muFrozen', { at: utcTime(user.restrictedUntil) })}</p>}
    </section>
    <section className="md-orders">
      <h2>{t('muBalances')}</h2>
      <div className="mu-balances">{user.accounts.map(a => <article key={a.kind}>
        <h3>{t('mu_' + a.kind)}</h3>
        <strong>{a.balance} {a.unit}</strong>
        <small>{t('muBalanceParts', { held: a.heldBalance, total: a.totalBalance })}</small>
      </article>)}</div>
      <p>{t('muChain')}</p>
    </section>
    <UserEntries idx={user.idx}/>
  </>;
}

type Scope = ChangeTransactionRestrictionRequest['scope'];
const scopeLabels = {
  transfer: 'scope_transfer', merchant_payment: 'scope_merchant_payment', deposit: 'scope_deposit',
  withdrawal: 'scope_withdrawal', reward_transfer: 'scope_reward_transfer',
} satisfies Record<Scope, string>;

function RestrictionPanel({ user, busy, setSaving, onChange, reload }: {
  user: ManagedUserDetails; busy: boolean; setSaving: (saving: boolean) => void;
  onChange: (value: TransactionRestrictions) => void; reload: () => void;
}) {
  const { client } = useAuth(), { t } = useTranslation();
  const [scope, setScope] = useState<Scope>();
  const [reason, setReason] = useState('');
  const [confirming, setConfirming] = useState(false);
  const [error, setError] = useState<unknown>();
  const { scopes, revision } = user.restrictions;
  const restore = scope && scopes.includes(scope);
  function select(next?: Scope) {
    setScope(next); setReason(''); setConfirming(false);
  }
  async function save() {
    if (!scope || !confirming || !reason.trim() || busy || error !== undefined) return;
    setSaving(true);
    try {
      const body: ChangeTransactionRestrictionRequest = {
        scope, operation: restore ? 'restore' : 'restrict', reason: reason.trim(), revision,
      };
      const result = await client.request('/users/' + user.idx + '/transaction-restrictions',
        decodeData<TransactionRestrictions>, { method: 'PUT', body });
      onChange(result);
      select();
    } catch (e) {
      setError(e);
    } finally { setSaving(false); }
  }
  return <section className="md-orders mu-restrictions" aria-label={t('scopeTitle')}>
    <div className="md-bar"><h2>{t('scopeTitle')}</h2><small>{t('opRevision')} {revision}</small></div>
    <p>{t('scopeHelp')}</p>
    {error !== undefined ? <>
      <Failure error={error}/><Button disabled={busy} onClick={reload}>{t('scopeReload')}</Button>
    </> : <>
      <div className="mu-scopes">{(Object.keys(scopeLabels) as Scope[]).map(key => {
        const blocked = scopes.includes(key);
        return <button key={key} disabled={busy || confirming} type="button" aria-pressed={scope === key}
          onClick={() => select(key)} data-blocked={blocked}>
          {t(scopeLabels[key])}<strong>{t(blocked ? 'scopeBlocked' : 'scopeAllowed')}</strong>
        </button>;
      })}</div>
      {scope && <div className="mu-decision">
        <strong>{t(restore ? 'scopeRestore' : 'scopeRestrict', { scope: t(scopeLabels[scope]), idx: user.idx })}</strong>
        <p>{t('scopeHint_' + scope)}</p>
        <label>{t('scopeReason')}<Input.TextArea value={reason} maxLength={512} disabled={busy || confirming}
          onChange={e => setReason(e.target.value)}/></label>
        <div className="md-actions">
          {confirming ? <Button type="primary" danger={!restore} disabled={busy} loading={busy} onClick={() => void save()}>
            {t(restore ? 'scopeConfirmRestore' : 'scopeConfirmRestrict')}</Button>
            : <Button disabled={!reason.trim() || busy} onClick={() => setConfirming(true)}>{t('scopeReview')}</Button>}
          <Button disabled={busy} onClick={() => select()}>{t('boCancel')}</Button>
        </div>
      </div>}
    </>}
  </section>;
}

function UserSearch({ initialIdx }: { initialIdx: string }) {
  const { client } = useAuth();
  const { t } = useTranslation();
  const [by, setBy] = useState<SearchBy>('idx');
  const [value, setValue] = useState(initialIdx);
  const [query, setQuery] = useState<ManagedUserLookupRequest | undefined>(initialIdx ? { by: 'idx', value: initialIdx } : undefined);
  const [user, setUser] = useState<ManagedUserDetails>();
  const [reason, setReason] = useState('');
  const [confirming, setConfirming] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<unknown>();
  useEffect(() => {
    if (!query) return;
    const controller = new AbortController();
    const { signal } = controller;
    void client.request('/users/lookup', decodeData<ManagedUserDetails>, { method: 'POST', body: query, signal }).then(
      result => { if (!signal.aborted) setUser(result); },
      reason => { if (!signal.aborted) setError(reason); },
    );
    return () => controller.abort();
  }, [client, query]);

  function clearResult() {
    setQuery(undefined);
    setUser(undefined);
    setError(undefined);
    setReason('');
    setConfirming(false);
  }

  async function update() {
    if (!user || saving || !reason.trim()) return;
    setSaving(true);
    setError(undefined);
    try {
      const body: ManagedUserStatusRequest = { idx: user.idx, status: user.status === 'active' ? 'disabled' : 'active', reason: reason.trim() };
      const result = await client.request('/user/status', decodeUser, { method: 'POST', body });
      setUser({ ...user, ...result });
      setReason('');
    } catch (e) {
      setError(e);
    } finally {
      setConfirming(false);
      setSaving(false);
    }
  }
  const loading = !!query && !user && error === undefined;
  return <section className="desktop-page merchant-dashboard managed-users">
    <h1>{t('boUsers')}</h1>
    <form className="mu-search md-orders" onSubmit={e => {
      e.preventDefault();
      if (saving || !value.trim()) return;
      clearResult();
      setQuery({ by, value: value.trim() });
    }}>
      <label>{t('muFindBy')}<select value={by} disabled={saving} onChange={e => {
        clearResult(); setBy(e.target.value as SearchBy); setValue('');
      }}>
        {Object.entries(searchLabel).map(([k, key]) => <option key={k} value={k}>{t(key)}</option>)}
      </select></label>
      <label>{t(searchLabel[by])}<Input value={value} disabled={saving} onChange={e => { clearResult(); setValue(e.target.value); }}
        autoComplete="off" maxLength={512} required/></label>
      <Button type="primary" htmlType="submit" aria-label={t('boSearch')} loading={loading} disabled={saving || !value.trim()}>{t('boSearch')}</Button>
    </form>
    {error !== undefined && !user && <Failure error={error}/>}
    {user && <>
      <UserProfile user={user}/>
      <RestrictionPanel key={user.idx} user={user} busy={saving || confirming} setSaving={setSaving}
        onChange={restrictions => setUser({ ...user, restrictions })} reload={() => {
          clearResult(); setBy('idx'); setValue(user.idx); setQuery({ by: 'idx', value: user.idx });
        }}/>
      <div className="mu-controls">
        <UserLimitPlan key={user.idx} idx={user.idx}/>
        <section className="bo-form">
          <h2>{t('muAccess')}</h2>
          <p>{t(user.status === 'active' ? 'muDisableHint' : 'muEnableHint')}</p>
          <label>{t('boReason')}<Input.TextArea maxLength={512} value={reason} disabled={confirming} onChange={e => setReason(e.target.value)}/></label>
          {!confirming ? <Button danger={user.status === 'active'} disabled={saving || !reason.trim()} onClick={() => setConfirming(true)}>
            {t(user.status === 'active' ? 'boDisable' : 'boEnable')}
          </Button> : <>
            <p>{t(user.status === 'active' ? 'muConfirmDisable' : 'muConfirmEnable', { idx: user.idx })}</p>
            <div className="md-actions">
              <Button loading={saving} onClick={() => void update()}>{t('boConfirm')}</Button>
              <Button disabled={saving} onClick={() => setConfirming(false)}>{t('boCancel')}</Button>
            </div>
          </>}
          {error !== undefined && <Failure error={error}/>}
        </section>
      </div>
    </>}
  </section>;
}

export function Users() {
  const { key, state } = useLocation();
  return <UserSearch key={key} initialIdx={state?.userIdx ?? ''}/>;
}
