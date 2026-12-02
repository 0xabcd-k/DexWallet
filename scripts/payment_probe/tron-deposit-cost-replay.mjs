// Read-only replay of A02/A03 transfers, prior platform delegations and an unrelated reclaim.
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { utils } from 'tronweb';
import { ENDPOINT, hex, tron } from './tron-live-core.mjs';

const platform = hex('TPDBmTxJWYucGk5VjDsSi6jBdvVjpCnCsH');
const wallet = hex('TDHZum2JgP2ZgfnveW9f3VM3UjaafdJXio');
async function read(method, body = {}) {
  const response = await fetch(ENDPOINT + '/walletsolidity/' + method, {
    method: 'POST', body: JSON.stringify(body), headers: { 'Content-Type': 'application/json' },
    signal: AbortSignal.timeout(30000),
  });
  assert(response.ok, method + ' HTTP ' + response.status);
  const value = await response.json();
  assert(!value.Error && !value.error, method + ' failed');
  return value;
}
const blockAt = num => read('getblockbynum', { num });
const [genesis, head] = await Promise.all([blockAt(0), read('getnowblock')]);
assert.equal(genesis.blockID, '0000000000000000d698d4192c56cb6be724a558448e2684802de4d6cd8690dc');

async function receipt(id, owner, type, signer = owner) {
  const [tx, info] = await Promise.all([read('gettransactionbyid', { value: id }), read('gettransactioninfobyid', { value: id })]);
  assert.equal(tx.txID, id);
  assert.equal(info.id, id);
  assert(info.blockNumber > 0 && info.blockNumber <= head.block_header.raw_data.number);
  const block = await blockAt(info.blockNumber);
  assert.equal(block.block_header.raw_data.number, info.blockNumber);
  assert.equal(block.block_header.raw_data.timestamp, info.blockTimeStamp);
  const matches = block.transactions.filter(item => item.txID === id);
  assert.equal(matches.length, 1);
  assert.equal(matches[0].raw_data_hex, tx.raw_data_hex);
  assert.deepEqual(matches[0].signature, tx.signature);
  assert.deepEqual(matches[0].ret, tx.ret);
  assert.equal(tx.ret.length, 1);
  assert.equal(tx.ret[0].contractRet, 'SUCCESS');
  assert(['', 'SUCESS'].includes(info.result ?? ''));
  assert.equal(tx.raw_data.contract.length, 1);
  assert.equal(tx.raw_data.contract[0].type, type);
  assert.equal(tx.raw_data.contract[0].parameter.value.owner_address, owner);
  assert(utils.transaction.txCheck(tx), 'raw_data, protobuf and hash must agree');
  assert.equal(tx.signature.length, 1);
  assert.equal(hex(tron.trx.ecRecover(tx)), signer);
  const { net_fee: bandwidthSun = 0, energy_fee: energySun = 0, net_usage: bandwidth = 0, energy_usage_total: energy = 0 } = info.receipt;
  const totalSun = info.fee ?? 0;
  for (const n of [totalSun, bandwidthSun, energySun, bandwidth, energy]) assert(Number.isSafeInteger(n) && n >= 0);
  const otherSun = totalSun - bandwidthSun - energySun;
  assert(otherSun >= 0);
  return { tx, info, cost: { id, block: info.blockNumber, bandwidth, energy, bandwidthSun, energySun, otherSun, totalSun } };
}

for (const asset of ['trx', 'usdt']) {
  for (const scope of ['self', 'beneficiary']) {
    const path = '../../backend/logic/chainreceipt/testdata/tron-' + asset + '-' + scope + '-deposit.json';
    const { quote, evidence, userSignature } = JSON.parse(await readFile(new URL(path, import.meta.url)));
    const { tx, info, cost } = await receipt(quote.MessageSHA256, wallet, asset === 'trx' ? 'TransferContract' : 'TriggerSmartContract');
    assert.equal(tx.raw_data_hex, evidence.transaction.raw_data_hex);
    assert.equal(tx.signature[0].toLowerCase(), userSignature.toLowerCase());
    assert.deepEqual(info, evidence.info);
    console.log(JSON.stringify({ asset, scope, quote: quote.QuoteIdx, ...cost }));
  }
}

const grants = [
  ['5ccf788801687ae47e381d91f7e2c9159d78407b74ca91262b04026f163222a2', 'BANDWIDTH', 500],
  ['3b20bf5e6bf0b5bb54fd90bafdd307cec27b8993619d1c0058de2b0cabb0c430', 'ENERGY', 1],
  ['613c92053ffc7e952359bd4cc3436fd27c122daa646eec5da63c81d9b34ce222', 'ENERGY', 227],
  ['e7b3c7159b831de605d9552bbcf87fc16a203bb0064db2490cf1b32e5c0e6238', 'BANDWIDTH', 356],
  ['514be83c51c1274ea485b26fc5da48351e3cb201f9c0dddec47cf3ccaeb61d1c', 'BANDWIDTH', 140],
];
for (const [id, resource, stakeTrx] of grants) {
  const { tx, cost } = await receipt(id, platform, 'DelegateResourceContract');
  const value = tx.raw_data.contract[0].parameter.value;
  assert.equal(value.receiver_address, wallet);
  assert.equal(value.resource ?? 'BANDWIDTH', resource);
  assert.equal(value.balance, stakeTrx * 1_000_000);
  console.log(JSON.stringify({ resource, stakeTrx, memoBytes: (tx.raw_data.data ?? '').length / 2, ...cost }));
}

const reclaim = await receipt('91400d3283f828a15698792611731abfb625862e84a3de1d520490cd1f0a4db5',
  '41a34b1392868ed953a0fc5abc71c6bb5007790fcd', 'UnDelegateResourceContract', '414451ced5717d179ea40ca6b6c1d3a81cfbdb7060');
const reclaimed = reclaim.tx.raw_data.contract[0].parameter.value;
assert.equal(reclaimed.resource, 'ENERGY');
assert.equal(reclaimed.balance, 888_000_000);
assert.equal(reclaimed.receiver_address, '41676cc5f04052b22e9a40722fd7388a9be5f0431c');
console.log(JSON.stringify({ unrelatedReclaimStakeSun: reclaimed.balance, ...reclaim.cost }));
const grantsNow = await read('getdelegatedresourcev2', { fromAddress: platform, toAddress: wallet });
console.log(JSON.stringify({ currentPlatformDelegation: grantsNow.delegatedResource ?? [] }));
