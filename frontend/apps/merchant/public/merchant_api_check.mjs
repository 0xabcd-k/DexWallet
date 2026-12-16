// Run on the enterprise server with Node.js 20+.
import { createHash, createPrivateKey, randomBytes, sign } from 'node:crypto';
import { readFile } from 'node:fs/promises';

async function check() {
  const [origin, merchant, revision, audience, keyFile, orderNo] = process.argv.slice(2);
  if (!origin || !merchant || !/^[1-9]\d*$/.test(revision) || !Number.isSafeInteger(Number(revision)) || !audience || !keyFile) {
    throw new Error('Usage: node merchant_api_check.mjs ORIGIN MERCHANT_IDX VERSION AUDIENCE PRIVATE_KEY_FILE [ORDER_NO]');
  }
  const base = new URL(origin);
  const local = base.protocol === 'http:' && ['localhost', '127.0.0.1', '[::1]'].includes(base.hostname);
  if ((!local && base.protocol !== 'https:') || base.username || base.password || base.href !== base.origin + '/') {
    throw new Error('Provide the HTTPS API origin, or loopback HTTP for local development.');
  }
  const key = createPrivateKey(await readFile(keyFile));
  if (key.asymmetricKeyType !== 'ec' || key.asymmetricKeyDetails?.namedCurve !== 'prime256v1') {
    throw new Error('Expected a P-256 private key.');
  }
  if (orderNo !== undefined && !/^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$/.test(orderNo)) throw new Error('Invalid order number.');
  const method = orderNo ? 'GET' : 'POST';
  const target = orderNo ? '/v1/merchant-api/orders/' + orderNo : '/v1/merchant-api/identity';
  const challenge = randomBytes(16).toString('hex');
  const body = orderNo ? undefined : JSON.stringify({ challenge });
  const now = Math.floor(Date.now() / 1000);
  const claims = {
    iss: merchant, aud: audience, version: Number(revision), iat: now, exp: now + 60,
    jti: randomBytes(16).toString('hex'), method, target,
    body_sha256: createHash('sha256').update(body ?? '').digest('hex'),
  };
  const encode = value => Buffer.from(JSON.stringify(value)).toString('base64url');
  const input = encode({ alg: 'ES256', typ: 'JWT' }) + '.' + encode(claims);
  const signature = sign('sha256', Buffer.from(input), { key, dsaEncoding: 'ieee-p1363' });
  const res = await fetch(new URL(target, base), {
    method, body, redirect: 'error', signal: AbortSignal.timeout(10000),
    headers: { 'Content-Type': 'application/json', Authorization: 'Bearer ' + input + '.' + signature.toString('base64url') },
  });
  const reply = await res.json();
  if (!res.ok || reply.code !== 'OK') throw new Error('HTTP ' + res.status + ' ' + reply.code + ' traceId=' + reply.traceId);
  if (orderNo) {
    if (reply.data?.orderNo !== orderNo || !reply.data.idx) throw new Error('Unexpected order.');
  } else if (reply.data?.merchantIdx !== merchant || reply.data?.credentialVersion !== claims.version || reply.data?.challenge !== challenge) {
    throw new Error('Unexpected merchant identity, credential version or challenge.');
  }
  console.log(JSON.stringify(reply.data));
}

check().catch(error => { console.error(error.message); process.exitCode = 1; });
