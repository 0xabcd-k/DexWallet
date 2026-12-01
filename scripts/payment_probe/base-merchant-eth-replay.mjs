import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import {
  decodeAbiParameters, decodeFunctionData, decodeFunctionResult, encodeAbiParameters, encodeFunctionData,
  encodePacked, hashStruct, hashTypedData, keccak256, maxUint256, maxUint64, parseAbi, parseUnits,
  recoverTypedDataAddress, size, stringToHex, toFunctionSelector, toHex,
  toRlp, zeroHash,
} from 'viem';
import {
  ACCOUNT_CODE, CHAIN_ID, ENFORCERS, MANAGER, delegationParameters, expectedCaveats,
  managerAbi, paymentData, typedDelegation,
} from './base-eth-core.mjs';
import { ORACLE, json, oracleAbi } from './base-live-core.mjs';

const load = async path => JSON.parse(await readFile(new URL(path, import.meta.url), 'utf8'));
const f = await load('./testdata/base-merchant-eth.json');
const historical = await load('../../backend/logic/chainreceipt/testdata/base-eth-beneficiary-deposit.json');
const endpoint = process.env.DEXWALLET_TEST_BASE_DEPOSIT_RPC || 'https://sepolia.base.org';
const exactExecution = '0x146713078D39eCC1F5338309c28405ccf85Abfbb'; // Framework v1.3.0
const allowanceAbi = parseAbi([
  'function getAvailableAmount(bytes32,address,bytes) view returns (uint256,bool,uint256)',
]);

async function rpc(method, params) {
  const response = await fetch(endpoint, { method: 'POST', headers: { 'content-type': 'application/json' },
    body: JSON.stringify({ jsonrpc: '2.0', id: 1, method, params }), signal: AbortSignal.timeout(15000) });
  assert(response.ok, method + ' HTTP ' + response.status);
  const reply = await response.json();
  if (reply.error) throw new Error(method + ': ' + json(reply.error));
  assert('result' in reply, 'Missing result for ' + method);
  return reply.result;
}

const tag = blockHash => ({ blockHash, requireCanonical: true });
const blockAt = height => rpc('eth_getBlockByNumber', [height, false]);
const at = tag(f.blockHash);
const call = (tx, block = at) => rpc('eth_call', [tx, block]);
const oracle = async (method, arg, block = at) => BigInt(await call({ to: ORACLE,
  data: encodeFunctionData({ abi: oracleAbi, functionName: method, args: [arg] }) }, block));
async function remainingAllowance(grant, block) {
  const typed = typedDelegation(grant);
  const hash = hashStruct({ primaryType: typed.primaryType, types: typed.types, data: grant });
  const period = grant.caveats.find(c => c.enforcer.toLowerCase() === ENFORCERS.period.toLowerCase());
  const request = { abi: allowanceAbi, functionName: 'getAvailableAmount' };
  const data = await call({ to: ENFORCERS.period,
    data: encodeFunctionData({ ...request, args: [hash, MANAGER, period.terms] }) }, block);
  return decodeFunctionResult({ ...request, data })[0];
}

// Reconstruct the expired authorization without a wallet, private key or broadcasting.
assert.equal(BigInt(await rpc('eth_chainId', [])), BigInt(CHAIN_ID));
const [sample, expired, final] = await Promise.all([
  blockAt(toHex(f.block)), blockAt(toHex(f.block + 2000)), blockAt('finalized'),
]);
assert.equal(sample.hash, f.blockHash);
assert(f.start <= Number(sample.timestamp) && Number(sample.timestamp) < f.expiry);
assert(f.expiry < Number(expired.timestamp) && BigInt(expired.number) <= BigInt(final.number));
assert.equal(await rpc('eth_getCode', [f.authorizer, at]), ACCOUNT_CODE);
assert.equal(await rpc('eth_getCode', [f.payee, at]), '0x');
assert.notEqual(await rpc('eth_getCode', [exactExecution, at]), '0x');

const unit = 10n ** 18n;
const rate = parseUnits(f.usdPerEth, 18);
const principal = (parseUnits(f.orderUsd, 18) * unit + rate - 1n) / rate;
const gross = principal + BigInt(f.budgetWei.total);
assert.equal(gross, BigInt(f.grossWei));
const salt = keccak256(stringToHex('dexwallet:merchant:base-sepolia:eth:' + f.orderIdx + ':' + f.quoteIdx));
assert.equal(salt, f.salt);
const execution = encodePacked(['address', 'uint256'], [f.payee, gross]);
const caveats = expectedCaveats({ start: f.start, expiry: f.expiry, sponsor: f.payee }, gross)
  .map(c => c.enforcer === ENFORCERS.calldata ? { enforcer: exactExecution, terms: execution, args: '0x' } : c);
const grant = { delegate: f.payee, delegator: f.authorizer, authority: toHex(maxUint256),
  salt: BigInt(salt), caveats, signature: f.signature };
const typed = typedDelegation(grant);
assert.equal(hashTypedData(typed), f.digest);
assert.equal(await recoverTypedDataAddress({ ...typed, signature: f.signature }), f.authorizer);
const context = encodeAbiParameters(delegationParameters, [[grant]]);
const redeem = { from: f.payee, to: MANAGER, data: paymentData(context, f.payee, gross) };

// Bound the unsigned type-2 envelope with maximum-width nonce, gas limit and fee fields.
const encodedFields = toRlp([toHex(CHAIN_ID), toHex(maxUint64), toHex(maxUint256), toHex(maxUint256),
  toHex(maxUint64), MANAGER, '0x', redeem.data, []]);
const unsignedSize = BigInt(1 + size(encodedFields)), referenceGas = 391673n;
const history = await rpc('eth_feeHistory', ['0x1', sample.number, [50]]);
assert.equal(BigInt(history.oldestBlock), BigInt(sample.number));
assert.equal(BigInt(history.baseFeePerGas[0]), BigInt(sample.baseFeePerGas));
const l2 = referenceGas * (BigInt(history.baseFeePerGas[1]) + BigInt(history.reward[0][0]));
const [l1, operator] = await Promise.all([
  oracle('getL1FeeUpperBound', unsignedSize), oracle('getOperatorFee', referenceGas),
]);
for (const [key, value] of Object.entries({ l2, l1, operator, total: l2 + l1 + operator })) {
  assert.equal(value, BigInt(f.budgetWei[key]), key);
}

assert.equal(await call(redeem), '0x');
const estimatedGas = BigInt(await rpc('eth_estimateGas', [redeem, sample.number]));
assert(estimatedGas > 0n && estimatedGas <= referenceGas);
for (const [recipient, amount, data] of [
  [f.payee, gross - 1n, '0x'], [f.payee, gross + 1n, '0x'],
  [f.authorizer, gross, '0x'], [f.payee, gross, '0x01'],
]) {
  await assert.rejects(call({ ...redeem, data: paymentData(context, recipient, amount, data) }),
    /ExactExecutionEnforcer:invalid-execution|NativeTokenPeriodTransferEnforcer:transfer-amount-exceeded|AllowedTargetsEnforcer:target-address-not-allowed/);
}
const wrongCaller = new RegExp(toFunctionSelector('InvalidDelegate()') + '|InvalidDelegate|RedeemerEnforcer', 'i');
await assert.rejects(call({ ...redeem, from: f.authorizer }), wrongCaller);
await assert.rejects(call(redeem, tag(expired.hash)), /TimestampEnforcer:expired-delegation/);
const twice = encodeFunctionData({ abi: managerAbi, functionName: 'redeemDelegations',
  args: [[context, context], [zeroHash, zeroHash], [execution, execution]] });
await assert.rejects(call({ ...redeem, data: twice }), /NativeTokenPeriodTransferEnforcer:transfer-amount-exceeded/);
assert.equal(await remainingAllowance(grant, tag(expired.hash)), gross);

// Reprice one historical, finalized deposit using its own budget. Its ledger is separate.
const ref = historical.evidence.receipt;
const receipt = await rpc('eth_getTransactionReceipt', [ref.transactionHash]);
assert.equal(receipt.transactionHash, ref.transactionHash);
assert.equal(receipt.blockHash, ref.blockHash);
assert.equal(receipt.blockHash, (await blockAt(receipt.blockNumber)).hash);
assert(BigInt(receipt.blockNumber) <= BigInt(final.number));
assert.equal(receipt.status, '0x1');
const priorCall = decodeFunctionData({ abi: managerAbi, data: historical.evidence.transaction.input });
const [[priorGrant]] = decodeAbiParameters(delegationParameters, priorCall.args[0][0]);
const priorBlock = await blockAt(toHex(BigInt(receipt.blockNumber) - 1n));
assert.equal(await remainingAllowance(priorGrant, tag(priorBlock.hash)), parseUnits(historical.quote.PayQuantity, 18));
assert.equal(await remainingAllowance(priorGrant, tag(receipt.blockHash)), 0n);
const gasUsed = BigInt(receipt.gasUsed);
const actual = gasUsed * BigInt(receipt.effectiveGasPrice) + BigInt(receipt.l1Fee)
  + await oracle('getOperatorFee', gasUsed, tag(receipt.blockHash));
const priorBudget = parseUnits(historical.quote.MaxGas, 18);
assert(actual > 0n && actual < priorBudget);
const refund = priorBudget - actual;
assert.equal(refund, 2633228771262n);
const refundTx = { from: f.payee, to: f.authorizer, value: toHex(refund), data: '0x' };
assert.equal(await call(refundTx), '0x');
const refundGas = BigInt(await rpc('eth_estimateGas', [refundTx, sample.number]));
assert(refundGas > 21000n, 'Fixture returns change to an EIP-7702 wallet');
assert.equal((await blockAt(sample.number)).hash, f.blockHash);
console.log(json({ block: f.block, principalWei: principal, feeBudgetWei: l2 + l1 + operator,
  grossWei: gross, unsignedSize, estimatedGas, historicalFeeWei: actual, historicalChangeWei: refund, refundGas }));
