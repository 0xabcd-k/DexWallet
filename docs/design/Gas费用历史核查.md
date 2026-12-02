# Gas 费用历史核查

2026-12-02，按用户确认的全项目费用宗旨，核对截至提交 `acfc245` 的产品规则、四链九个测试资产的充值与本人提现、已实施的五条商户付款通道、App 文案以及结算和恢复测试。本文记录核查时的行为与待改项。新规则以[业务规则](../product/02业务规则.md#手续费边界)和[逐项审核 K07](链上资金费用逐项审核.md#已确认基线)为准。

## 直接影响新付款的差异

| 优先事项 | 旧行为与触发条件 | 按新宗旨应如何处理 |
| --- | --- | --- |
| 1. A07 商户付款最终失败 | Solana Devnet SOL、USDC、项目测试 USDT 的失败分支重开订单。Base Sepolia ETH、USDC 的最终回滚分支保存实际费用，向付款人收零。两者均未区分平台过错和普通失败。App 中英文也承诺失败费用由平台承担。[Solana 结算](../../backend/logic/deposit/merchant_sol_settlement.go) · [Base 结算](../../backend/logic/deposit/merchant_base_settlement.go) · [App 文案](../../frontend/apps/user/src/locales/index.ts) | 正常成功的主交易已按原单收取费用。新单在签名前还要明确普通失败的承担人和可执行来源，例如经过授权的费用预留。确认本金未转出再释放本金。零实耗、普通失败、平台造成浪费、责任未定分开处理。来源未落实的通道不按新规则开放 |
| 2. A07 Base 退回未用预算 | 两种资产均从平台钱包发起第二笔交易，原费用计算只结算主交易。历史实转中，USDC 退差另花 268,118,933,263 wei，ETH 退差另花 442,158,738,599 wei，均由平台最终承担。[退差执行](../../backend/logic/deposit/merchant_base_change.go) · [授权上限与退差计算](../../backend/logic/chainassets/merchant_base_payment.go) · [两笔实转](工程工作记录/06-商户与支付结算/6.5-链上支付/04验证记录.md) | 先评估能否省去第二笔链上交易。若是正常完成订单所必需的退差，应在原单列明该笔 Gas 的承担人、预算和可扣来源。若查明是平台错误造成的额外交易，相应 Gas 由平台承担。旧单已承诺退还的未用预算须足额退回，不能临时少退 |
| 3. A07 Nile TRX 草案 | 同一固化块中两笔普通转账，实际烧费分别为 0 和 0.266 TRX。此前建议意外烧费就由平台全额补回，无论原因。该通道仅做过只读验证。[回执对照](工程工作记录/06-商户与支付结算/6.5-链上支付/04验证记录.md#tron-nile-原生-trx-商户付款只读验证) | 已撤回无条件补款。区分谁的钱包已被扣、谁最终承担，以及是否确有平台原因。零燃烧收零，钱包已付抵同笔费用。平台代广播无法锁住带宽，需先解决烧费上限、承担人及失败来源，再做商户实转。[修订草案](链上资金费用逐项审核.md#a07-tron-nile-原生-trx-商户付款待审核规则) |
| 4. C08 超预算、精度尾差 | Base 商户费用按授权封顶，并按支付币最小单位换算。A05 本人提现按原单上限及美元美分精度结算。以前部分规则将全部超额或尾差直接归平台。[Base 商户结算](../../backend/logic/chainassets/merchant_base_payment.go) · [提现失败可扣额](../../backend/logic/withdrawal/failure.go) | 保留授权上限和原单舍入。执行前预计超限须重新报价确认，已发生的差额按原币记录。需区分估算错误、网络价格变化和最小计费单位的差额，不能仅凭未能扣回就定性为平台浪费。如何在新单预算或授权精度内结清正常成本，待逐场景审核 |

## 其余既有资金路径

| 场景 | 核查结果与依据 |
| --- | --- |
| 中心化收付款 | 美元互转、奖励转入、纯余额商户付款费为零，符合。商户以后申请链上结算另算一笔业务。余额退款、组合付款的余额分项继续适用零费规则。[纯余额商户付款](../../backend/logic/backoffice/balance_payment.go) · [零费边界](../product/02业务规则.md#手续费边界) |
| A02/A03 本人及代他人充值，Solana 三币、Base 两币 | 成功路径符合。平台先付，按链上实收扣本次实际 Gas，使用原单汇率给受益人记净额。Solana 核对实际签名费与原单，Base 实耗超过授权转核验。本金未收到时，Solana 可记录最终失败，Base 回滚可进入核验。当前成功到账款不能覆盖此类普通失败，仍缺独立费用来源和判责结算。[Solana 核算](../../backend/logic/chainassets/solana_deposit_execution.go) · [Solana 失败记录](../../backend/logic/deposit/sol_execution.go) · [Base 结算与回滚](../../backend/logic/deposit/base_execution.go) |
| A02/A03 本人及代他人充值，TRON TRX、测试 USDT | 平台提供带宽，代币还需 Energy。零烧费且资源匹配才自动入账，异常烧费或失败记录实际费用并转核验。零烧费路径符合。钱包自行燃烧、平台委托交易实耗和资源租赁如何分别结清，尚无完整业务规则。[资源校验](../../backend/logic/chainassets/tron_deposit_fee.go) · [入账与转审核](../../backend/logic/deposit/tron_execution.go) |
| A02/A03 本人及代他人充值，TON、测试 USDT | 平台中继，成功按实耗扣回。Jetton 已剔除付款代币钱包原储备已支付的部分，避免二次扣费。失败或超限转核验，普通失败费用来源仍待补。另发现归属风险：原生 TON 汇总多笔交易的总费用，Jetton 汇总各步费用再扣发送方已付，均需核对其中有无属于平台钱包历史期间的存储费被计入本单。原生成功样本的发起交易含 12 nanoton 存储费，单凭总额不能认定全部归本单或认定已造成多扣。中继余款另按 C12 核查。[TON 费用组成](../../backend/logic/chainreceipt/ton_deposit.go) · [Jetton 费用组成](../../backend/logic/chainreceipt/ton_jetton_deposit.go) · [结算](../../backend/logic/deposit/ton_execution.go) · [成功样本](../../backend/logic/chainreceipt/testdata/ton-self-deposit-credit.json) |
| A05 本人美元提现，四链九个测试资产 | 主体符合。平台出款，提现人承担授权内、可归属本次的实际费用。普通最终失败按原授权实耗结算，平台原因退用户冻结，责任待查先保留可扣费用。旧单无失败费授权全退。保留首次收款额外费用的预算、余额不足拒绝及实际需要更多时才提示。超额与尾差仍按上表第 4 项复核。[共用失败判责](../../backend/logic/withdrawal/failure.go) · [Solana](../../backend/logic/withdrawal/solana.go) · [Base](../../backend/logic/withdrawal/base_execution.go) · [Nile](../../backend/logic/withdrawal/tron_execution.go) · [TON](../../backend/logic/withdrawal/ton.go) · [Jetton](../../backend/logic/withdrawal/ton_usdt_execution.go) |
| A01/A04/A06/A08–A11，A07 其余链币 | 直接转账的 App 准备、收款监听和提现到本人已有技术基础，不能据此认定手动充值、给他人出金、组合支付、商户结算或退款已按新规则结费。普通外部转入的发送费在来源端支付。A09 商户结算及 A10/A11 正常退款已有商户承担建议，具体分配仍需逐条审核。A07 Nile 测试 USDT、TON 与测试 Jetton 也须分别明确费用来源。[A 场景清单](链上资金费用逐项审核.md#a-主交易场景) · [工程阶段](../engineering/工程阶段与工作清单.md) |
| B01–B09 异常与平台资金操作 | 用户原因的额外转账由获授权的责任方承担，平台误发或重复执行造成的额外成本由平台承担。原因未知先核查，未产生实耗收零，恢复查单本身免费，这些方向一致。B05 归集、B06 备付调拨原建议一律由平台承担，现改为记录用途、核实浪费，正常共用成本的分摊与授权另审。没有分摊依据时不能向某个历史订单收费。[B 场景清单](链上资金费用逐项审核.md#b-异常与平台资金场景) |

**网络实耗与其他资金分列。** Solana ATA 可回收的免租储备、TRON 质押本金、TON 收款账户实际补储、中继退回或留存的余款、支付给收款人的 1 nanoton 通知款，都应按各自资金性质记录。为开户、委托或退回这些款项另发交易而产生的实际 Gas 仍按宗旨判责。平台自身历史存储成本按归属核查。服务费、加价和资源租金需各自有定价依据和授权。[金额、费率与结算口径 C01–C12](链上资金费用逐项审核.md#c-金额费率与结算口径)

## 新规则的实施顺序

1. 先修正 A07 五条已实施通道的普通失败来源，以及 Base 退差的执行方式和授权。按场景确认由付款人还是商户承担、币种、上限及收取方式，再同步报价、App 告知、账务、回执和测试。
2. 复核 A02/A03 失败与异常烧费的费用来源，分离 TON 充值中可归属本单的费用与历史存储成本。A05 沿用原判责流程，补核超额和精度差的来源。Nile 新商户通道按修订草案逐项确认。
3. 切换时按原单保存的规则版本处理已签、在途和已结算订单。未授权的旧单不得补扣用户或商户。新报价的普通费用没有可执行授权来源时不开放该代付方式。现有测试网的历史实现及文案在改造前仍可能返回旧结果。

验收应能从同一订单核对链上实耗、先付金额、最终承担人、已授权金额、钱包已付部分及应补退差额。覆盖零实耗、普通成功和普通失败、平台多花的部分、原因未知、授权不足、钱包已付和重复恢复。相同交易只能结算一次。[项目验收](../testing/验收与场景追踪.md)

本次复跑报价、充值、提现、链上回执与商户业务的五个 Go 包测试。在隔离数据库重放 Solana 商户结算、Base 两币商户恢复，以及 Solana 和 TON 的提现失败用例。测试验证了上述旧行为，也标出了新规则实施后要调整的断言。[Solana 商户](../../backend/tests/integration/merchant_sol_payment_test.go) · [Base 商户](../../backend/tests/integration/merchant_base_recovery_test.go) · [Solana 提现](../../backend/tests/integration/withdrawal_failure_test.go) · [TON 提现](../../backend/tests/integration/ton_withdrawal_failure_test.go)
