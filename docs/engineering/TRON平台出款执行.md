# TRON Nile 平台出款

5.3 第十六至十八批接通内部执行器 `chainsend.NewTRON`。平台测试账户使用单个 owner 权限签名，可向指定地址发送原生 TRX 或显式配置的 Nile 测试 USDT。显式执行工具为 `backend/tools/tron_payout_nile`。后台可接手已签名原单，在重启后继续确认 TRX 和测试 USDT。5.6 已接入本人美元余额提原生 TRX 和项目测试 USDT 的订单、固化回执和美元结算。生产签名待接入。

## 原单与签名

原生 TRX 金额精确到 sun，1 TRX 等于 1,000,000 sun。准备时校验 Base58Check 收付款地址、正整数金额和稳定请求键，向已核对创世块的 Nile FullNode 读取引用区块。原单保留完整引用块 ID、高度、时间戳、十分钟有效期、原始 protobuf 字节及其 SHA-256 txID。相同请求键只能复用相同付款人、收款人和金额。不同请求键碰到完全相同的交易字节时返回冲突，原请求继续持有该 txID。

原生 TRX 签名消息只含标准 TransferContract。链上签名覆盖协议规定的引用块片段、时间戳、到期时间、双方地址和本金。测试签名器以单独查询的 Nile 创世块和引用块为依据，用 TronWeb 独立编码并核对原始字节与 txID。Go 执行器重建授权字段并恢复签名者地址，先保存原签名，再将相同字节交给节点。[TRON 交易格式](https://developers.tron.network/docs/tron-protocol-transaction) · [官方签名及广播流程](https://developers.tron.network/docs/api-signature-and-broadcast-flow)

## 测试 USDT 的授权、到账与费用

`PrepareUSDT` 固定 Nile 网络、平台地址、收款地址、具体测试代币合约、十进制最小单位金额和以 sun 计的 `FeeLimitSun`。两个测试币均为六位小数，各自使用包含合约地址的资产 ID。同一请求键修改其中任一付款字段会产生冲突。执行器在新建、绑定签名和广播时检查服务端配置的合约。更换配置后，已有签名的交易仍可按原合约核对固化结果。

签名只授权一个 `TriggerSmartContract` 调用，目标是预定合约的 `transfer(address,uint256)`，附带 TRX 为零。Go 和离线 TronWeb 分别生成完整字节并比较 txID。费用上限随原交易签名，控制调用方为 Energy 承担的最高成本。带宽及实际燃烧的 TRX 另按回执记录。[TRON 合约调用](https://developers.tron.network/reference/triggersmartcontract) · [FeeLimit 与 Energy](https://developers.tron.network/docs/set-feelimit)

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

在 Android App 的余额提现页选择「TRON Nile · 测试 TRX」，输入普通钱包地址和美元支出上限。页面展示模拟到账 TRX、预计网络费、带宽耗尽时的网络费预算、预计美元支出、TRX/USD 汇率及来源。修改币种、金额或地址会清除旧试算，过期后需要重新试算。按本笔交易预计新增的烧费显示美元提示，差额为零时省略。

local/dev 服务可独立配置 `Withdrawal.NileTRXPreviewTreasury`、`Withdrawal.MinUSD` 和 `Withdrawal.MaxUSD`，并在 `ChainAssets.Networks` 配置 `tron-nile` 节点，在 `ChainAssets.DepositQuotes.Assets` 配置 `tron-nile:trx`。沿用 Kraken 新鲜行情或显式的隔离测试价表。省略平台地址时入口关闭。仅开启试算不需要出款密钥、风控判定或其他链的提现配置。[行情配置](测试网充值报价.md)

App 使用 `GET /v1/user/withdrawal-channel` 的 `nileTrxPreviewEnabled` 发现该入口，再调用 `POST /v1/user/withdrawals/nile-trx-preview`，请求字段为 `recipient` 和 `totalUsd`。沿用已登录 App 身份、限额及链查询限流。该接口只读，Mini App 无权调用，建单和扣费由下文的独立开关控制。收款地址的激活状态不证明钱包归属。当前按普通钱包的实际激活状态和对应最坏烧费预算试算，实际出款的开户、成功及失败收费规则见[逐项审核表](../design/链上资金费用逐项审核.md)。

先将美元上限按本次汇率向下折成整数 sun，再使用相同 Nile 参考块和费率，按实际转账编码求出「净额 + 全额燃烧预算」可覆盖的最大到账量。费用预算以本次链参数计算。平台钱包余额须能覆盖净额及预算。预计美元支出按「净额 + 预计燃烧」乘本次汇率，向下取至美分。

2026-11-30 线上只读试算，使用固定测试价 $0.30/TRX 和 $5.00 上限，得到 **16.398666 TRX**。本笔需 268 点带宽，当前预计烧费为零，预算 **0.268 TRX**，预计支出 **$4.91**。另外采集了 Nile 头块 73153722 附近的节点返回字段。在隔离 HTTP 测试中回放这些字段并耗尽带宽，同额试算的预计费用变为 0.268 TRX，预计支出 $4.99。两种情况下订单数和冻结数均保持原值。[Nile 节点观测](../../backend/logic/chainassets/testdata/nile-trx-withdrawal-preview.json)

在 `backend/` 运行以下命令，用实时 Nile 参数和上述固定测试汇率复验。

```bash
DEXWALLET_TEST_NILE_TRX_WITHDRAWAL_PREVIEW=1 go test -tags integration ./logic/chainassets -run '^TestLiveNileTRXWithdrawalPreview$' -count=1 -v
```

## App 本人 TRX 提现与实耗结算

App 使用 `GET /v1/user/withdrawal-channel` 的 `nileTrxEnabled` 判断能否建单。开启需将数据库升级至 business 58，在上述 local/dev 配置中设置 `Withdrawal.EnableNileTRX: true` 和显式 mock 风控。仅配置 `NileTRXPreviewTreasury` 仍可只读试算。后台恢复使用同一平台地址的 `TRONRecovery.Sender`。Mini App 只能查询本人的订单和账单。

1. App 调用 `POST /v1/user/withdrawals/quote`，提交 `assetId=tron-nile:trx`、自己的收款地址及美元支出上限。已激活地址按普通带宽计价；未激活地址预留实时开户费和开户带宽费用。确认页显示固定到账 TRX、当前预计网络费、最坏情况下的带宽烧费预算、预计美元扣款与原单汇率。
2. 用户调用 `POST /v1/user/withdrawals/{idx}/confirm` 并接受 `failureFeeRule=a05_nile_trx_v1`。服务冻结美元上限，按风控结果进入待执行或人工审核。已冻结且尚未签名的原单支持撤销。
3. 签名前再次核对收款地址、固定净额、费率、可用资金和原单的 TRX/USD 汇率。需要提高用户预算、收款地址不再合格或汇率变化时，释放原冻结，提示重新报价。节点暂时不可用时保留原单供重试。签名后的标准 TransferContract、txID 与订单关系在一次数据库事务中保存，再按原交易广播。
4. 固化交易、回执和所在区块须对应同一份原签名、收付款地址及金额。固化回执的 fee 含开户固定烧费，net_fee 为带宽烧费，差额须与原单开户费率一致或为零。仅用实际燃烧的 sun 计网络费，免费或质押带宽按零计。成功扣款为「固定净额 + 授权内实际烧费」按原单汇率换算后向下取到美分。一次核销同时退还未用美元。交易过期、节点超时或证据不一致时继续追踪原 txID。
5. 原生转账有一致的固化失败证据后，释放本金，仅为授权范围内可收取的实际费用保留美元。普通失败按实耗扣取，超出预算的成本由平台承担。平台原因退回全部冻结金额。可扣费用为零时直接全退。人工判责沿用管理端提现审核并保留审计记录。[逐项审核](../design/链上资金费用逐项审核.md)

从 `backend/` 执行以下命令。使用隔离配置、相同的公开订单 idx 和原单金额。签名工具读取测试私钥的本地 JSON 文件，后续恢复进程仅需原单。

```bash
go run ./tools/tron_withdrawal_nile order -f "$config" -action authorize -order "$idx" -recipient "$recipient" -total-usd "$total" -sponsor-key-file "$testkey"
go run ./tools/tron_withdrawal_nile order -f "$config" -action step -order "$idx"
```

2026-11-30 在 Nile 固化区块 **73154147** 实转 **0.733 TRX**。本单冻结 $0.30，使用隔离价表 $0.30/TRX，预算 0.267 TRX。实耗 0 TRX，按美分向下核销 $0.21，退还 $0.09。签名进程退出后，由无密钥进程按原 txID 广播、追踪并结算。第三个进程重跑后仍是一笔广播、一张核销凭证、冻结余额为零。[交易浏览器](https://nile.tronscan.org/#/transaction/257d12d3450fb5dbfede8dbb2e281fc3e33e8b01c4ca6eada2357c4c6a70bcde) · [原签名、固化区块及回执字段](../../backend/logic/chainreceipt/testdata/tron-payout-withdrawal-trx.json)

隔离 MySQL 测试以该笔实转的公开字段为基准，模拟回执实耗 0.300 TRX，高于 0.267 TRX 的授权上限。成功时扣满 $0.30。普通最终失败仅扣 $0.08，平台原因全退 $0.30。回执费用与资源明细不符、或失败状态与包含该交易的区块不符时，仍保留原冻结。这些费用和失败案例均为回放。可通过 `go test -tags integration ./tests/integration -run '^TestNileTRXWithdrawal(Settlement|Migration|Requote)$'` 复验。

## A05 本人提项目测试 USDT 的网络成本

2026-11-30，在 Nile 参考块 **73154474** 对同一平台钱包、同一代币合约、同一转账数量做了两次只读模拟。合约为 `TYGk3YPGFa7ZLhXfDBd5QzN9Ms9DmPC9tn`，六位精度，平台作为调用方承担 100% 的 Energy。水龙头的同名合约有不同的 Energy 分摊设置。本批工具限定项目测试合约，复用现有的运行代码校验、平台代币余额检查与模拟 `Transfer` 事件核对。[项目测试合约与部署者分摊](测试网充值报价.md#tron-nile-测试-usdt-的-energy-与带宽)

| 向已激活普通钱包转入 0.001 测试 USDT | 模拟前的代币余额 | 所需 Energy | 预计 Energy 烧费 | 带宽及预计烧费 | 预计合计 |
| --- | ---: | ---: | ---: | ---: | ---: |
| 项目收款钱包 | 19.971 USDT | 14,650 | 1.465 TRX | 345 点，0.345 TRX | **1.810 TRX** |
| 零代币余额的对照钱包 | 0 USDT | 29,650 | 2.965 TRX | 345 点，0.345 TRX | **3.310 TRX** |

两次模拟均取每点 Energy 100 sun、每点带宽 1,000 sun。当时平台可用 Energy 为零，质押带宽 214 点、免费带宽 244 点，各自都不足 345 点，所以预计全额燃烧带宽费用。有部分 Energy 时，只计算欠缺的点数。这两个数字用于解释此次价差。新订单须按其收款地址和合约状态重新模拟。[两组费用快照及参考块](../../backend/logic/chainassets/testdata/nile-usdt-withdrawal-cost.json) · [TRON 资源模型](https://developers.tron.network/docs/resource-model)

本次比较显式输入了 **3 TRX** 的 `fee_limit`，仅用于限制调用方 Energy。以本次编码及带宽单价计算，加上全烧带宽 0.345 TRX，得到 **3.345 TRX** 的网络费预算。对照钱包若改用 2 TRX 的 Energy 上限，工具会拒绝给出估算。签名前需要针对同一收款地址、数量、合约及最新链参数重新试算。TRON 节点按请求分别读取资源与合约状态，最终成本取固化回执。[TRON 合约模拟](https://developers.tron.network/reference/triggerconstantcontract)

本轮又从 Nile Solidity 节点查回同一平台、收款钱包、项目合约、数量及 `fee_limit` 的历史实转。区块 **72904289** 的成功回执记录 Energy 燃烧 **1.465 TRX**、带宽燃烧 **0.345 TRX**，总额 **1.810 TRX**，与本次第一组模拟一致。第二组只对公开地址做了模拟。TRON 账户尚未激活的第三个样本在当时版本的试算入口返回 `WITHDRAWAL_NILE_ACCOUNT_REQUIRED`。本批没有建单、冻结美元、签名或广播。[历史实转](https://nile.tronscan.org/#/transaction/d99794d074889d307443087f42022df0ae6d40b0f9e14a4369eece9bd187d059) · [原单和固化回执](../../backend/logic/chainreceipt/testdata/tron-payout-usdt-fixture.json)

在 `backend/` 执行以下只读命令可复验。两组分别使用 `TDHZum2JgP2ZgfnveW9f3VM3UjaafdJXio` 与 `TKGRE6oiU3rEzasue4MsB6sCXXSTx9BAe3` 作收款地址。结果随合约状态、链参数及平台资源余额变化。用户收费规则在[逐项审核表](../design/链上资金费用逐项审核.md)中单列。

```bash
go run ./tools/tron_withdrawal_nile usdt -sender TPDBmTxJWYucGk5VjDsSi6jBdvVjpCnCsH -recipient TDHZum2JgP2ZgfnveW9f3VM3UjaafdJXio -atoms 1000 -fee-limit-sun 3000000
go test ./logic/chainassets -run '^TestNileUSDTWithdrawal' -count=1
```

## App 本人项目测试 USDT 提现

App 支持将本人美元余额提至 Nile 普通钱包，包括未激活地址，收款地址可以持有零个项目测试 USDT。报价与签名前分别用原收款地址和实际转账数量模拟合约。App 确认页列出代币合约、固定到账量、USDT/USD 和 TRX/USD 汇率、预计 Energy 烧费、预计带宽烧费及两项合计的授权上限。资源覆盖部分计零。用户确认原单费用规则 `a05_nile_usdt_v1` 后冻结美元。Mini App 可查询本人账单。[逐项审核结论](../design/链上资金费用逐项审核.md)

美元消费上限先减去网络费用预算的美元值，再按原单 USDT/USD 换算成收款数量，向下取至六位小数。网络费用预算等于签名中的 Energy 上限加上该单签交易耗尽带宽时的费用。签名前重新核对收款资格、两条汇率、合约、代币持仓和网络费预算。报价条件超出原授权时释放冻结，订单进入重新报价。平台资金不足或节点暂时不可用时保留原单供重试。

固化节点返回原签名、区块和回执后，成功到账须匹配原合约的唯一 `Transfer`、付款方、收款方及数量。原单保存日志序号。回执总费用须等于实际燃烧的 Energy 和带宽之和。成功扣款为原单本金美元值加上授权内实际网络费的美元值，总额向下取到美分，余款返回可用余额。原交易固化失败时先退本金及超出可计网络费的冻结额，普通失败仅收授权内实耗，平台原因全退。结果未知继续查原 txID。[TRON 固化交易回执](https://developers.tron.network/reference/gettransactioninfobyid)

**本地接入。** 数据库升至 business 58 后，在 local/dev 的 `Withdrawal` 配置里设置已有的 `NileTRXPreviewTreasury`、美元限额、mock 风控，以及正数 `NileUSDTEnergyLimitSun`。后者为零时关闭新测试 USDT 提现。本次实转显式使用 3,000,000 sun。Nile 节点须配置项目测试合约和同一报价源的两条资产汇率。USDT 提现可与 TRX 提现独立开启。平台签名工具沿用 App 原单，资产示例和无密钥恢复命令如下，均在 `backend/` 执行。

```bash
asset='tron-nile:usdt:TYGk3YPGFa7ZLhXfDBd5QzN9Ms9DmPC9tn'
go run ./tools/tron_withdrawal_nile order -f "$config" -action authorize -order "$order_idx" -asset "$asset" -recipient "$recipient" -total-usd "$total_usd" -sponsor-key-file "$test_key_file"
go run ./tools/tron_withdrawal_nile order -f "$config" -action step -order "$order_idx"
```

**2026-11-30 真实测试网验证。** 在项目控制的收款钱包收到 **0.006632 测试 USDT**，固化区块 **73154911**，转账日志序号 **0**。原测试报价每 USDT 为 $0.98、每 TRX 为 $0.30，美元冻结 $1.01，网络费预算 3.345 TRX。实际 Energy 烧掉 1.465 TRX，带宽烧掉 0.345 TRX，总费用 1.810 TRX。账本扣 $0.54，退回 $0.47，冻结归零。独立的无密钥进程接手续办和重读原单，保持一笔广播和一张核销凭证。零代币余额地址只做模拟。固化失败、费用超限、证据矛盾及并发判责使用隔离数据库回放验证。[链上交易](https://nile.tronscan.org/#/transaction/fbde939ab214ee213ea328422cca1a7a035fb6d7ebf69e00fa7a04f0d60ddcc1) · [用于复验的原单和固化证据](../../backend/logic/chainreceipt/testdata/tron-payout-withdrawal-usdt.json)

## TRON Nile TRX 商户结算

平台从独立配置的 Nile 钱包签名，按原交易核对收款地址、数量、固化区块和实耗。签名工具与商户申请、费用判责及后台恢复配置见[商户结算实施记录](../design/工程工作记录/06-商户与支付结算/6.9-商户结算/03实施记录.md#tron-nile-trx-商户结算)。实转和未激活地址对照见[验证记录](../design/工程工作记录/06-商户与支付结算/6.9-商户结算/04验证记录.md#tron-nile-trx-商户结算)。

## TRON Nile 项目测试 USDT 商户结算

使用原项目测试合约和已审核的商户地址，复用 Nile 受控签名工具和固化核验。两种汇率、Energy 上限、带宽及重试规则见[商户结算实施记录](../design/工程工作记录/06-商户与支付结算/6.9-商户结算/03实施记录.md#tron-nile-项目测试-usdt-商户结算)。实转与零余额钱包对照见[验证记录](../design/工程工作记录/06-商户与支付结算/6.9-商户结算/04验证记录.md#tron-nile-项目测试-usdt-商户结算)。
