import { QueueBack, useQueueFocus } from './queue-focus';
import { useEffect, useState } from 'react';
import { Button, Input, Popconfirm, Space, Table, Tag } from 'antd';
import { decodeData, decodeItems } from '@dexwallet/api-client';
import type {
  ApplyBalanceRefundRequest, BalanceRefundData, MerchantOrderData, ReviewBalanceRefundRequest,
} from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { Failure, useAuth } from './auth';
import { Paging } from './paging';

const queue = '/balance-refunds';

export function MerchantRefund({ order, reload }: { order: MerchantOrderData; reload: () => void }) {
  const { t } = useTranslation(), { client } = useAuth();
  const [reason, setReason] = useState(''), [busy, setBusy] = useState(false), [error, setError] = useState<unknown>();
  if (!order.paymentIdx || order.paidMethod !== 'balance' || (!order.refundEnabled && !order.refundState)) return null;
  const waiting = order.refundState === 'awaiting_funds';
  const canApply = order.refundEnabled && (waiting || order.refundableUsd === order.amountUsd);
  const applicationReason = waiting ? order.refundReason : reason.trim();
  async function apply() {
    if (!canApply || !applicationReason || busy || !order.paymentIdx) return;
    setBusy(true); setError(undefined);
    const body: ApplyBalanceRefundRequest = {
      paymentIdx: order.paymentIdx, amountUsd: order.amountUsd, reason: applicationReason,
      attempt: (order.refundAttempt ?? 0) + (waiting ? 0 : 1),
    };
    try {
      await client.request('/orders/' + encodeURIComponent(order.orderNo) + '/refund', decodeData<MerchantOrderData>, { method: 'POST', body });
      reload();
    } catch (e) { setError(e); } finally { setBusy(false); }
  }
  return <section className="bo-form">
    <h2>{t('rfTitle')}</h2>
    <dl className="merchant-summary">
      <div><dt>{t('rfAvailable')}</dt><dd>{order.refundableUsd} USD</dd></div>
      {order.refundIdx && <>
        <div><dt>{t('rfId')}</dt><dd>{order.refundIdx}</dd></div>
        <div><dt>{t('rfAmount')}</dt><dd>{order.refundAmountUsd} USD</dd></div>
        <div><dt>{t('rfState')}</dt><dd>{t('rf_' + order.refundState)}</dd></div>
        <div><dt>{t('rfReason')}</dt><dd>{order.refundReason}</dd></div>
        {order.reviewReason && <div><dt>{t('moReviewReason')}</dt><dd>{order.reviewReason}</dd></div>}
      </>}
    </dl>
    {waiting && <p>{t('rfFundsHint')}</p>}
    {order.refundState === 'pending' && <p>{t('rfHeld')}</p>}
    {canApply && <>
      <p>{t('rfHint')}</p>
      {!waiting && <label>{t('rfReason')}<Input.TextArea maxLength={512} disabled={busy} value={reason} onChange={e => setReason(e.target.value)}/></label>}
      <Popconfirm title={t('rfConfirm')} description={order.orderNo + ' · ' + order.amountUsd + ' USD'}
        okText={t('rfSubmit')} cancelText={t('boCancel')} onConfirm={apply}>
        <Button type="primary" disabled={!applicationReason || busy}>{t(waiting ? 'rfRetry' : 'rfApply')}</Button>
      </Popconfirm>
    </>}
    {error !== undefined && <Failure error={error}/>}
  </section>;
}

function Review({ row, reload }: { row: BalanceRefundData; reload: () => void }) {
  const { t } = useTranslation(), { client } = useAuth();
  const [reason, setReason] = useState(''), [busy, setBusy] = useState(false), [error, setError] = useState<unknown>();
  async function review(decision: ReviewBalanceRefundRequest['decision']) {
    if (!reason.trim() || busy) return;
    const body: ReviewBalanceRefundRequest = { paymentIdx: row.paymentIdx, amountUsd: row.amountUsd, reason, decision };
    setBusy(true); setError(undefined);
    try {
      await client.request(queue + '/' + encodeURIComponent(row.idx) + '/review', decodeData<BalanceRefundData>, { method: 'POST', body });
      reload();
    } catch (e) { setError(e); } finally { setBusy(false); }
  }
  return <div className="bo-form">
    <dl className="merchant-summary">
      <div><dt>{t('rfId')}</dt><dd>{row.idx}</dd></div>
      <div><dt>{t('moMerchantId')}</dt><dd>{row.merchantIdx}</dd></div>
      <div><dt>{t('orReceipt')}</dt><dd>{row.paymentIdx}</dd></div>
      <div><dt>{t('rfPayer')}</dt><dd>{row.payerIdx}</dd></div>
      <div><dt>{t('rfReason')}</dt><dd>{row.reason}</dd></div>
      {row.reviewedAt > 0 && <div><dt>{t('moReviewReason')}</dt><dd>{row.reviewReason} · {new Date(row.reviewedAt).toLocaleString()}</dd></div>}
    </dl>
    {(row.state === 'pending' || row.state === 'awaiting_funds') && <>
      <p>{t(row.state === 'pending' ? 'rfHint' : 'rfWaitingAdmin')}</p>
      <label>{t('moReviewReason')}<Input.TextArea disabled={busy} maxLength={512} value={reason} onChange={e => setReason(e.target.value)}/></label>
      <Space>{(['approve', 'reject'] as const).map(decision =>
        <Popconfirm key={decision} title={t('rfConfirm_' + decision)} description={row.orderNo + ' · ' + row.amountUsd + ' USD · ' + row.payerIdx}
          okText={t('rfDecision')} cancelText={t('boCancel')} onConfirm={() => review(decision)}>
          <Button danger={decision === 'reject'} disabled={busy || !reason.trim() || decision === 'approve' && row.state !== 'pending'}>{t('rf_' + decision)}</Button>
        </Popconfirm>)}</Space>
    </>}
    {error !== undefined && <Failure error={error}/>}
  </div>;
}

export function BalanceRefundQueue() {
  const { t } = useTranslation(), { client, session } = useAuth();
  const [page, setPage] = useState(1), [refresh, setRefresh] = useState(0);
  const { idx, query } = useQueueFocus(page);
  const [rows, setRows] = useState<BalanceRefundData[]>(), [error, setError] = useState<unknown>();
  const reload = () => setRefresh(n => n + 1);
  useEffect(() => {
    const c = new AbortController();
    setRows(undefined); setError(undefined);
    void client.request(queue + query, decodeItems<BalanceRefundData>(), { signal: c.signal }).then(
      v => { if (!c.signal.aborted) setRows(v); }, e => { if (!c.signal.aborted) setError(e); });
    return () => c.abort();
  }, [client, session.generation, query, refresh]);
  return <section className="desktop-page"><h1>{t('rfQueue')}</h1>{idx && <QueueBack/>}
    <Button onClick={reload}>{t('opRefresh')}</Button>
    {error !== undefined ? <Failure error={error}/> : !rows ? <p role="status">{t('common:loading')}</p> :
      <Table rowKey="idx" dataSource={rows} pagination={false} locale={{ emptyText: t('rfEmpty') }}
        expandable={{ defaultExpandAllRows: !!idx, expandedRowRender: row => <Review row={row} reload={reload}/>,
          expandIcon: ({ record, expanded, onExpand }) => <Button type="link" aria-expanded={expanded} onClick={e => onExpand(record, e)}>{t('rfDetails')}</Button> }}
        columns={[
          { title: t('rfMerchant'), dataIndex: 'merchantName' }, { title: t('orNo'), dataIndex: 'orderNo' },
          { title: t('rfAmount'), render: (_, r) => r.amountUsd + ' USD' },
          { title: t('rfState'), render: (_, r) => <Tag>{t('rf_' + r.state)}</Tag> },
          { title: t('whCreated'), render: (_, r) => new Date(r.createdAt).toLocaleString() },
        ]}/>}
    {!idx && <Paging page={page} count={rows?.length ?? 0} busy={!rows && error === undefined} onPage={setPage}/>}
  </section>;
}
