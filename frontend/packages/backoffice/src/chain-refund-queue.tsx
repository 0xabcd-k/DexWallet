import { QueueBack, useQueueFocus } from './queue-focus';
import { type ReactNode, useEffect, useState } from 'react';
import { Button, Input, Popconfirm, Space, Table, Tag } from 'antd';
import { decodeData, decodeItems } from '@dexwallet/api-client';
import type { TonRefundData, ReviewTonRefundRequest, BaseRefundData, SolRefundData, ReviewBaseRefundRequest, ReviewSolRefundRequest } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { Failure, useAuth } from './auth';
import { Paging } from './paging';

type ReviewRow = (SolRefundData | BaseRefundData | TonRefundData) & { reviewedAt?: number };
type ReviewRequest = ReviewBaseRefundRequest & ReviewSolRefundRequest & ReviewTonRefundRequest;
type QueueProps<R extends ReviewRow> = {
  queue: string;
  title: string;
  quantity: (row: R) => string;
  details: (row: R) => ReactNode;
};

function Review<R extends ReviewRow>({ row, reload, queue, details, quantity }: QueueProps<R> & { row: R; reload: () => void }) {
  const { t } = useTranslation(), { client } = useAuth();
  const [reason, setReason] = useState(''), [busy, setBusy] = useState(false), [error, setError] = useState<unknown>();
  async function review(decision: ReviewRequest['decision']) {
    if (!reason.trim() || busy || (row.state !== 'pending' && row.state !== 'approved')) return;
    const body: ReviewRequest = { paymentIdx: row.paymentIdx, expectedState: row.state, reason, decision };
    setBusy(true); setError(undefined);
    try {
      await client.request(queue + '/' + encodeURIComponent(row.idx) + '/review', decodeData<R>, { method: 'POST', body });
      reload();
    } catch (e) { setError(e); } finally { setBusy(false); }
  }
  return <div className="bo-form">
    <dl className="merchant-summary">
      <div><dt>{t('rfId')}</dt><dd>{row.idx}</dd></div>
      <div><dt>{t('moMerchantId')}</dt><dd>{row.merchantIdx}</dd></div>
      <div><dt>{t('orReceipt')}</dt><dd>{row.paymentIdx}</dd></div>
      <div><dt>{t('srWallet')}</dt><dd>{row.recipient}</dd></div>
      {details(row)}
      <div><dt>{t('rfReason')}</dt><dd>{row.reason}</dd></div>
      {!!row.reviewReason && <div><dt>{t('moReviewReason')}</dt><dd>{row.reviewReason}{row.reviewedAt && " · " + new Date(row.reviewedAt).toLocaleString()}</dd></div>}
    </dl>
    {(row.state === 'pending' || row.state === 'approved') && <>
      <p>{t('srStage')}</p>
      <label>{t('moReviewReason')}<Input.TextArea disabled={busy} maxLength={512} value={reason} onChange={e => setReason(e.target.value)}/></label>
      <Space>{(['approve', 'reject'] as const).map(decision =>
        (decision === 'reject' || row.state === 'pending') && <Popconfirm key={decision} title={t('srConfirm_' + decision)} description={row.orderNo + ' · ' + quantity(row) + ' · ' + row.recipient}
          okText={t('rfDecision')} cancelText={t('boCancel')} onConfirm={() => review(decision)}>
          <Button danger={decision === 'reject'} disabled={busy || !reason.trim()}>{t(row.state === 'approved' ? 'srCancel' : 'rf_' + decision)}</Button>
        </Popconfirm>)}</Space>
    </>}
    {error !== undefined && <Failure error={error}/>}
  </div>;
}

export function ChainRefundQueue<R extends ReviewRow>(props: QueueProps<R>) {
  const { queue, title, quantity } = props;
  const { t } = useTranslation(), { client, session } = useAuth();
  const [page, setPage] = useState(1), [refresh, setRefresh] = useState(0);
  const { idx, query } = useQueueFocus(page);
  const [rows, setRows] = useState<R[]>(), [error, setError] = useState<unknown>();
  const reload = () => setRefresh(n => n + 1);
  useEffect(() => {
    const c = new AbortController();
    setRows(undefined); setError(undefined);
    void client.request(queue + query, decodeItems<R>(), { signal: c.signal }).then(
      v => { if (!c.signal.aborted) setRows(v); }, e => { if (!c.signal.aborted) setError(e); });
    return () => c.abort();
  }, [client, session.generation, query, refresh, queue]);
  return <section className="desktop-page"><h1>{title}</h1>{idx && <QueueBack/>}
    <Button onClick={reload}>{t('opRefresh')}</Button>
    {error !== undefined ? <Failure error={error}/> : !rows ? <p role="status">{t('common:loading')}</p> :
      <Table rowKey="idx" dataSource={rows} pagination={false} locale={{ emptyText: t('rfEmpty') }}
        expandable={{ defaultExpandAllRows: !!idx, expandedRowRender: row => <Review {...props} row={row} reload={reload}/>,
          expandIcon: ({ record, expanded, onExpand }) => <Button type="link" aria-expanded={expanded} onClick={e => onExpand(record, e)}>{t('rfDetails')}</Button> }}
        columns={[
          { title: t('rfMerchant'), dataIndex: 'merchantName' }, { title: t('orNo'), dataIndex: 'orderNo' },
          { title: t('rfAmount'), render: (_, r) => quantity(r) },
          { title: t('rfState'), render: (_, r) => <Tag>{t('rf_' + r.state)}</Tag> },
          { title: t('whCreated'), render: (_, r) => new Date(r.submittedAt).toLocaleString() },
        ]}/>}
    {!idx && <Paging page={page} count={rows?.length ?? 0} busy={!rows && error === undefined} onPage={setPage}/>}
  </section>;
}
