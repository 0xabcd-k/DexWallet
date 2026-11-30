# TRON Nile 平台出款

5.3 第十六至十八批接通内部执行器 `chainsend.NewTRON`。平台测试账户使用单个 owner 权限签名，可向指定地址发送原生 TRX 或显式配置的 Nile 测试 USDT。显式执行工具为 `backend/tools/tron_payout_nile`。后台可接手已签名原单，在重启后继续确认 TRX 和测试 USDT。用户提现订单、生产签名与费用结算仍待接入。

## 原单与签名

原生 TRX 金额精确到 sun，1 TRX 等于 1,000,000 sun。准备时校验 Base58Check 收付款地址、正整数金额和稳定请求键，向已核对创世块的 Nile FullNode 读取引用区块。原单保留完整引用块 ID、高度、时间戳、十分钟有效期、原始 protobuf 字节及其 SHA-256 txID。相同请求键只能复用相同付款人、收款人和金额。不同请求键碰到完全相同的交易字节时返回冲突，原请求继续持有该 txID。

原生 TRX 签名消息只含标准 TransferContract。链上签名覆盖协议规定的引用块片段、时间戳、到期时间、双方地址和本金。测试签名器以单独查询的 Nile 创世块和引用块为依据，用 TronWeb 独立编码并核对原始字节与 txID。Go 执行器重建授权字段并恢复签名者地址，先保存原签名，再将相同字节交给节点。[TRON 交易格式](https://developers.tron.network/docs/tron-protocol-transaction) · [官方签名及广播流程](https://developers.tron.network/docs/api-signature-and-broadcast-flow)

## 测试 USDT 的授权、到账与费用

`PrepareUSDT` 固定 Nile 网络、平台地址、收款地址、具体测试代币合约、十进制最小单位金额和以 sun 计的 `FeeLimitSun`。两个测试币均为六位小数，各自使用包含合约地址的资产 ID。同一请求键修改其中任一付款字段会产生冲突。执行器在新建、绑定签名和广播时检查服务端配置的合约。更换配置后，已有签名的交易仍可按原合约核对固化结果。

签名只授权一个 `TriggerSmartContract` 调用，目标是预定合约的 `transfer(address,uint256)`，附带 TRX 为零。Go 和离线 TronWeb 分别生成完整字节并比较 txID。费用上限随原交易签名，控制调用方为 Energy 承担的最高成本。带宽及实际燃烧的 TRX 另按回执记录。[TRON 合约调用](https://developers.tron.network/reference/triggersmartcontract) · [FeeLimit 与 Energy](https://developers.tron.network/docs/feelimit)

确认出款需要固化交易的原签名、成功执行状态、区块包含证明，以及授权合约发出的唯一一条 `Transfer` 日志。核对该日志的发送方、收款方、金额并保存它在完整回执中的零基序号。两个测试合约都实测返回全零 ABI 字，但均发出匹配日志且两端余额实际变动。查无日志、出现多条候选日志或金额不符时保留原单供复查。用户提交的普通到账核验继续指定日志序号。

## 恢复与过期

| 原 txID 的观察结果 | 执行器的行为 |
| --- | --- |
| 已保存实收，或 Solidity 节点返回成功的固化交易和回执 | 核对原签名、发送人、收款人、本金、实付费用和固化区块，保存实收并确认出款。实收已提交而状态尚未写回时可离线恢复。 |
| 只看到部分固化证据，或 FullNode、待打包池已看到原交易 | 保留原单，等待固化。 |
| 两份固化查询均为空，且 FullNode 和待打包池均明确返回空对象 | 对尚未取得成功广播应答的有效授权，登记一次尝试并广播原字节。已有成功应答的单据继续观察。 |
| 节点断开、响应畸形、应答哈希不符或广播结果未知 | 保留原签名和尝试记录，下一次先查原 txID。 |
| 授权已过期，尚无固化实收 | 停止广播，继续核对原 txID。晚到的固化实收仍可完成原单。 |
| 执行失败或授权与链上证据不一致 | 返回可诊断错误，由调用方复查原单。 |

过期只关闭本次授权的广播窗口。判定资金结果仍需固化链证据，超时或单次空查询不能触发退款、换引用块或重新签名。账户资源消耗和实际燃烧的 TRX 分别保存在回执中。[TRON 广播错误与过期复查](https://developers.tron.network/docs/broadcast-and-rpc-errors) · [TRON 到账核验](TRON到账核验.md)

## 隔离复验

数据库要求 business 31。测试工具使用独立登记的测试库，从项目根目录加载专用测试配置。将工作目录 `work`、平台测试密钥文件 `testkey` 设为绝对路径，密钥文件只供离线签名进程读取。示例 policy JSON 如下。

```json
{"Network":"tron-nile","Key":"nile-native-example-01","Sender":"平台测试地址","Recipient":"已激活的测试收款地址","Sun":1000}
```

对于测试 USDT，在运行工具的 shell 通过 `DEXWALLET_CHAIN_TRON_NILE_TEST_USDT_CONTRACT` 或 `-usdt-contract` 配置经过核对的具体测试合约，并另行准备授权。以下为本批水龙头合约的参数示例，对照合约应使用各自的配置和请求键。

```json
{"Network":"tron-nile","Key":"nile-usdt-example-01","Sender":"平台测试地址","Recipient":"已激活的测试收款地址","Sun":0,"TokenContract":"TXYZopYRdj2D9XRtbG411XZZ3kM5VkAeBf","TokenAtoms":"1000","FeeLimitSun":3000000}
```

```bash
(cd backend && go build -o "$work/probe" ./tools/tron_payout_nile)
probe() { "$work/probe" -state "$work/run.json" -policy "$work/policy.json" "$@"; }
probe -action prepare > "$work/prepared.json"
```

使用可信 Nile FullNode 的 `/wallet/getblockbynum` 分别查询区块 0 和 prepared 中的 `RefHeight`。在 `reference.json` 保存对象，`genesis` 填区块 0 的 blockID，`block` 填引用块的查询结果。签名器会核对高度、块 ID 和时间。测试工具的签名入口接受 JavaScript 安全整数范围内的 sun 值。

```bash
node scripts/payment_probe/tron-payout-sign.mjs "$work/policy.json" "$work/prepared.json" "$work/reference.json" "$testkey" "$work/signature.hex"
probe -action bind -signed-file "$work/signature.hex"
probe -action step
probe -action status
```

等待固化期间反复对同一 run 执行 `step`。确认后用 `evidence` 导出原单、实收和 RPC 证据，再用 `cleanup` 清理本次专用库。当前实转、故障注入和复验结果见[TRX 和 USDT 验证记录](../design/工程工作记录/05-钱包与链上通道/5.3-平台链上收付基础/04验证记录.md)。

## 后台自动恢复

先暂停旧版本的 TRON 出款写入和显式执行工具，完成 business 31 迁移，再启动新版。仅在 local/dev 环境且运行模式为 dev 时启用。设置 `DEXWALLET_CHAIN_TRON_NILE_RPC_URL` 并在服务配置中提供平台付款地址。需要重播测试 USDT 时，在同一环境配置相符的 `DEXWALLET_CHAIN_TRON_NILE_TEST_USDT_CONTRACT`。已固化的原交易可按数据库保存的原合约核对。

```yaml
TRONRecovery:
  Sender: "替换为本环境的 Nile 平台付款地址"
```

省略 `TRONRecovery` 即关闭扫描。启用后只领取该地址的 `signed`、`submitted` 原单，直接使用已存签名。默认 1 个 worker，轮询间隔 5 秒，操作超时 30 秒，租约 60 秒，重试间隔 30 秒，每轮最多领取 60 次。对应配置为 `Workers`、`PollInterval`、`OperationTimeout`、`LeaseDuration`、`RetryInterval`、`MaxAttempts`。操作超时须在停机排空预算内，租约须长于操作超时。

- 每次领取后先查原 txID。固化查询、FullNode 和待打包池均明确查无交易，且原签名仍有效、尚无成功广播应答时，允许重播同一份字节。已有成功应答的原单只继续观察。
- 租约失效后可由其他实例接手。登记广播前再次校验租约和领取代次。显式执行工具遇到正在后台处理或人工复查的原单，也要遵守广播限制。
- 授权过期即停止广播，继续按重试间隔核对实收，直到确认或耗尽预算。签名无效、固化证据冲突、已固化的执行失败、试图重播已移出配置的代币，以及耗尽预算，都会进入 `review`。人工复查后可恢复同一原单的检查预算。
- 保存固化实收后，在同一次数据库更新中确认原单与调度，清除租约，并写回代币日志序号。服务在两次写入之间退出时，重启后可复用已存实收完成确认。停机时先停止领取，再等待正在执行的工作。

在 backend 目录运行运维工具。列表提供 txID、资产、最小单位金额、授权到期时间（Unix 毫秒）、广播与观察次数、最近错误及重试说明。`retry` 记录本机操作系统用户名和原因。以下命令依次列出待复查原单、恢复指定原单、处理一个到期任务。

```bash
go run ./tools/ton_recovery -network tron-nile -f /本机配置/nile.yaml -action list -state review
go run ./tools/ton_recovery -network tron-nile -f /本机配置/nile.yaml -action retry -key '<原请求键>' -reason '已核对原 txID 与固化进度'
go run ./tools/ton_recovery -network tron-nile -f /本机配置/nile.yaml -action run-once
```

## A05 本人美元余额提 TRX 的网络费用试算

在 `backend/` 运行以下命令可查询平台向指定地址支付固定数量 TRX 的网络费用。输入和输出金额单位均为 sun，1 TRX 等于 1,000,000 sun。工具只读，不需要密钥或数据库。美元报价、订单冻结和收费规则另按 [A05 逐项审核](../design/链上资金费用逐项审核.md) 推进。

```bash
go run ./tools/tron_withdrawal_nile -sender TPDBmTxJWYucGk5VjDsSi6jBdvVjpCnCsH -recipient TDHZum2JgP2ZgfnveW9f3VM3UjaafdJXio -sun 1000
```

2026-11-30，在 Nile 头块 73153279 前后查询两个收款地址。平台有 214 点可用质押带宽、498 点可用免费带宽。按 0.001 TRX 的单签普通转账编码，整笔需 266 点带宽，节点费率为每点 1,000 sun。另让 Nile 节点为两个地址各构造一次未签名转账，两次原始交易体均为 132 字节，与单签及执行结果预留合计 266 点。资源、账户和链参数分别读取，最终计费以交易所在区块为准。

| 收款地址状态 | 预计燃烧 | 带宽耗尽时的燃烧金额 | 费用构成 |
| --- | ---: | ---: | --- |
| 已激活的普通钱包 `TDHZum2JgP2ZgfnveW9f3VM3UjaafdJXio` | 0 TRX | 0.266 TRX | 质押带宽不足，单账户免费额度可覆盖整笔。若公共免费池也有足够额度，链上燃烧为零 |
| 未激活的对照地址 `TPgApMcrhvJRXMsAVEGEV21mNzZWfCKHAi` | 1.1 TRX | 1.1 TRX | 开户费 1 TRX。开户带宽倍率为 1，质押带宽不足，另烧固定的 0.1 TRX。质押足够时只烧开户费 |

已激活地址转账时，每种来源都须独立覆盖整笔带宽。质押和免费带宽都不够时，按整笔字节数烧 TRX。未激活地址采用另一套开户费率。以上数值随转账编码、平台资源和链参数变化，不能直接当作向用户扣款的金额。[TRON 资源模型](https://developers.tron.network/docs/resource-model) · [TRON 账户激活](https://developers.tron.network/docs/account) · [节点带宽处理规则](https://github.com/tronprotocol/java-tron/blob/develop/chainbase/src/main/java/org/tron/core/db/BandwidthProcessor.java)

此前 5.3 平台实转向同一已激活钱包支付 0.001 TRX。本轮重新从固化节点读取该原单回执，区块 72903969 记录带宽 266 点，实际燃烧为零，与估算大小相符。这笔历史交易用于核对网络成本，本轮 A05 只读工具没有发起新的提现。[历史平台出款原始证据](../../backend/logic/chainreceipt/testdata/tron-payout-trx.json) · [Nile 链上回执](https://nile.tronscan.org/#/transaction/97c6aa874bd636ef07dea85a7996aa2740c9a10ca833329b2c561911242e3593)

## App 用美元金额试算本人 TRX 提现

在 Android App 的余额提现页选择「TRON Nile · 测试 TRX」，输入已激活的普通钱包地址和美元支出上限。页面展示模拟到账 TRX、预计网络费、带宽耗尽时的网络费预算、预计美元支出、TRX/USD 汇率及来源。修改币种、金额或地址会清除旧试算，过期后需要重新试算。未激活的钱包会收到对应提示。

local/dev 服务可独立配置 `Withdrawal.NileTRXPreviewTreasury`、`Withdrawal.MinUSD` 和 `Withdrawal.MaxUSD`，并在 `ChainAssets.Networks` 配置 `tron-nile` 节点，在 `ChainAssets.DepositQuotes.Assets` 配置 `tron-nile:trx`。沿用 Kraken 新鲜行情或显式的隔离测试价表。省略平台地址时入口关闭。仅开启试算不需要出款密钥、风控判定或其他链的提现配置。[行情配置](测试网充值报价.md)

App 使用 `GET /v1/user/withdrawal-channel` 的 `nileTrxPreviewEnabled` 发现该入口，再调用 `POST /v1/user/withdrawals/nile-trx-preview`，请求字段为 `recipient` 和 `totalUsd`。沿用已登录 App 身份、限额及链查询限流。该接口只读，Mini App 无权调用，TRX 建单和确认扣费仍待独立接入。收款地址的激活状态不证明钱包归属。当前按已激活的普通钱包和全额燃烧预算试算，实际出款的开户、成功及失败收费规则见[逐项审核表](../design/链上资金费用逐项审核.md)。

先将美元上限按本次汇率向下折成整数 sun，再使用相同 Nile 参考块和费率，按实际转账编码求出「净额 + 全额燃烧预算」可覆盖的最大到账量。费用预算以本次链参数计算。平台钱包余额须能覆盖净额及预算。预计美元支出按「净额 + 预计燃烧」乘本次汇率，向下取至美分。

2026-11-30 线上只读试算，使用固定测试价 $0.30/TRX 和 $5.00 上限，得到 **16.398666 TRX**。本笔需 268 点带宽，当前预计烧费为零，预算 **0.268 TRX**，预计支出 **$4.91**。另外采集了 Nile 头块 73153722 附近的节点返回字段。在隔离 HTTP 测试中回放这些字段并耗尽带宽，同额试算的预计费用变为 0.268 TRX，预计支出 $4.99。两种情况下订单数和冻结数均保持原值。[Nile 节点观测](../../backend/logic/chainassets/testdata/nile-trx-withdrawal-preview.json)

在 `backend/` 运行以下命令，用实时 Nile 参数和上述固定测试汇率复验。

```bash
DEXWALLET_TEST_NILE_TRX_WITHDRAWAL_PREVIEW=1 go test -tags integration ./logic/chainassets -run '^TestLiveNileTRXWithdrawalPreview$' -count=1 -v
```
