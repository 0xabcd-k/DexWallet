// Read-only Nile comparison for A07. Both mined transfers predate merchant checkout.
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { utils } from 'tronweb';
import { ContractType, ENDPOINT, RESULT_BANDWIDTH, headerOptions, hex, tron } from './tron-live-core.mjs';

const prior = JSON.parse(await readFile(new URL(
  '../../backend/logic/chainreceipt/testdata/tron-trx-beneficiary-deposit.json', import.meta.url)));
const { quote, evidence } = prior;
const recipient = hex(quote.Recipient);
const payer = hex(quote.WalletAddress);
const burnedId = 'b2871095f7026c5d77b0a4292272f817066d96b44e426038c129b25fc61d7130';
async function read(api, body = {}) {
  const response = await fetch(ENDPOINT + '/' + api, {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body), signal: AbortSignal.timeout(15000),
  });
  assert(response.ok, api + ' HTTP ' + response.status);
  const data = await response.json();
  assert(!data.Error, api + ': ' + data.Error);
  return data;
}
const blockAt = num => read('walletsolidity/getblockbynum', { num });
const [genesis, block, reference, solid] = await Promise.all([
  blockAt(0), blockAt(evidence.info.blockNumber), blockAt(quote.TRONReference.Height),
  read('walletsolidity/getnowblock'),
]);
assert.equal(genesis.blockID, evidence.genesis.blockID);
assert.equal(block.blockID, evidence.block.blockID);
assert.equal(reference.blockID, quote.TRONReference.ID);
assert(solid.block_header.raw_data.number >= evidence.info.blockNumber);

async function checkTransfer(id, expected) {
  const [tx, info] = await Promise.all([
    read('walletsolidity/gettransactionbyid', { value: id }),
    read('walletsolidity/gettransactioninfobyid', { value: id }),
  ]);
  const members = block.transactions.filter(t => t.txID === id);
  assert.equal(members.length, 1);
  assert.deepEqual(members[0].raw_data_hex, tx.raw_data_hex);
  assert.deepEqual(members[0].signature, tx.signature);
  assert.equal(tx.txID, id);
  assert.equal(info.id, id);
  assert.equal(info.blockNumber, block.block_header.raw_data.number);
  assert.equal(info.blockTimeStamp, block.block_header.raw_data.timestamp);
  assert.deepEqual(tx.ret, [{ contractRet: 'SUCCESS' }]);
  assert.equal(info.result ?? 'SUCCESS', 'SUCCESS');
  assert.equal(tx.raw_data.contract.length, 1);
  const [action] = tx.raw_data.contract;
  assert.equal(action.type, ContractType.Transfer);
  assert.equal(action.parameter.type_url, 'type.googleapis.com/protocol.TransferContract');
  assert.deepEqual(action.parameter.value, expected.transfer);
  assert.equal(action.Permission_id ?? 0, 0);
  assert.equal(tx.raw_data.data, undefined);
  assert.equal(tx.raw_data.fee_limit, undefined);
  assert(utils.transaction.txCheck(tx));
  assert.equal(tx.signature.length, 1);
  assert.equal(hex(tron.trx.ecRecover(tx)), expected.transfer.owner_address);
  const encoded = utils.transaction.txJsonToPb(tx);
  encoded.addSignature(Buffer.from(tx.signature[0], 'hex'));
  assert.equal(encoded.serializeBinary().length + RESULT_BANDWIDTH, 266);
  assert.equal(info.fee ?? 0, expected.burnSun);
  assert.equal(info.receipt.net_fee ?? 0, expected.burnSun);
  assert.equal(info.receipt.net_usage ?? 0, expected.usedPoints);
  assert.equal(info.receipt.energy_usage_total ?? 0, 0);
  return tx;
}

const [covered] = await Promise.all([
  checkTransfer(quote.MessageSHA256, {
    transfer: { owner_address: payer, to_address: recipient, amount: 1000 },
    usedPoints: 266, burnSun: 0,
  }),
  checkTransfer(burnedId, {
    transfer: { owner_address: '4195a7dad3ea6735fda050993748844fcfcb1cc0be',
      to_address: '41aad72dabb8e39c460ebe91fbd3321b02708c4f64', amount: 1140 },
    usedPoints: 0, burnSun: 266000,
  }),
]);

// At the same reference block, identical principal and identical bytes reuse the deposit ID.
// Demonstrate a distinct, already-expired candidate without creating a wallet signature.
const options = headerOptions(reference);
const build = header => tron.transactionBuilder.sendTrx(quote.Recipient, 1000, quote.WalletAddress, header);
assert.equal((await build(options)).raw_data_hex, covered.raw_data_hex);
options.blockHeader.expiration -= 1;
const candidate = await build(options);
assert(utils.transaction.txCheck(candidate));
assert(candidate.raw_data.expiration < solid.block_header.raw_data.timestamp);
assert.notEqual(candidate.txID, covered.txID);
assert.deepEqual(candidate.raw_data, { ...covered.raw_data, expiration: options.blockHeader.expiration });

// These FullNode reads observe current resources and prices, independently of the mined receipts.
const [account, payee, grants, resource, params] = await Promise.all([
  read('wallet/getaccount', { address: payer }), read('wallet/getaccount', { address: recipient }),
  read('wallet/getdelegatedresourcev2', { fromAddress: hex(quote.FeePayer), toAddress: payer }),
  read('wallet/getaccountresource', { address: payer }), read('wallet/getchainparameters'),
]);
assert.equal(account.address, payer);
assert.equal(payee.address, recipient);
assert(Number.isSafeInteger(resource.TotalNetLimit) && resource.TotalNetLimit > 0);
const stakeSun = (grants.delegatedResource ?? []).reduce((sum, grant) => {
  assert.equal(grant.from, hex(quote.FeePayer));
  assert.equal(grant.to, payer);
  return sum + (grant.frozen_balance_for_bandwidth ?? 0);
}, 0);
const incomingStakeSun = account.acquired_delegated_frozenV2_balance_for_bandwidth ?? 0;
const ownStake = (account.frozen ?? []).some(f => f.frozen_balance > 0)
  || (account.frozenV2 ?? []).some(f => (f.type ?? 'BANDWIDTH') === 'BANDWIDTH' && f.amount > 0);
const onlySponsorStake = stakeSun > 0 && stakeSun === incomingStakeSun
  && !ownStake && !account.acquired_delegated_frozen_balance_for_bandwidth;
const prices = Object.fromEntries(params.chainParameter.map(p => [p.key, p.value ?? 0]));
assert(Number.isSafeInteger(prices.getTransactionFee) && Number.isSafeInteger(prices.getMemoFee));
console.log(JSON.stringify({ block: evidence.info.blockNumber, bandwidth: 266, coveredBurnSun: 0,
  otherBurnSun: 266000, expiredCandidateID: candidate.txID, observedAt: new Date().toISOString(),
  solidHeight: solid.block_header.raw_data.number, payerBalanceSun: account.balance ?? 0,
  sponsorStakeSun: stakeSun, incomingStakeSun, onlySponsorStake,
  availableStakedPoints: (resource.NetLimit ?? 0) - (resource.NetUsed ?? 0),
  availableFreePoints: (resource.freeNetLimit ?? 0) - (resource.freeNetUsed ?? 0),
  bandwidthPriceSun: prices.getTransactionFee, memoFeeSun: prices.getMemoFee }, null, 2));
