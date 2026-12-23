# SelenPay Cloud 控制台接口

所有接口同源，写请求使用 JSON。金额以元为单位传入十进制字符串，时间为 Unix 秒。列表为空时返回空数组。
GET /cloud/state => {email:string,plan:string,expires:number (0 free),used:number,quota:number,base_quota:number,bonus_quota:number,checkin:CheckinState,max_apps:number,max_shops:number,fee_defaults:Record<string,Record<string,Fee>>,apps:App[],shops:Shop[],orders:Order[],logs:Log[],stats:{count:number,paid:number,total:string,retry:number}} last 100 orders/logs, stats today. plan ids free starter pro business. quota is the base plan quota plus the current Beijing-month check-in bonus. CheckinState={checked_in:boolean,today:string,min_reward:number,max_reward:number,today_bonus:number,month_bonus:number,month_days:number,streak:number}.
App={pid,name,enabled:boolean,domains:string[],methods:string[] (wxpay,alipay),shops:string[] (shop IDs),notify_url,return_url,fixed:boolean}. Shop={id,name,base,goods,channels:string[],fees:Record<string,Fee>,channel,rate,minimum,priority:number,enabled:boolean,single,daily,principal_limit?:string,has_token:boolean}. Fee={rate:string,minimum:string}. Other fields string. POST /cloud/app sends App (empty pid new, rotate:true rotates) returns {pid,key?} show once. POST /cloud/shop sends Shop plus token (blank keep, id empty new) => {id}. POST /cloud/probe {id} => {msg}. Disable instead of delete. POST /cloud/domain {domain} => {record,value,verified:boolean} DNS TXT issue or recheck. Verified domains required.
Order={pid,trade_no,out_trade_no,shop,name,type,money,fee,pay_amount,state,notify,created:number}. Log={trade_no,created:number,status:number,elapsed_ms:number,success:boolean,attempt:number,reason:string}. POST /cloud/check or /cloud/resend {trade_no} => {msg}. GET /cloud/orders?page=1&q=... => {orders:Order[]} 50/page. GET /cloud/logs?page=1&q=... => {logs:Log[]} q exact trade_no (orders also out_trade_no). POST /cloud/checkin {} => {msg:string,bonus:number,quota:number,base_quota:number,bonus_quota:number,checkin:CheckinState}. A successful request gives a cryptographically secure random 1 to 10 orders of check-in quota for the current Beijing calendar month. The same Beijing date can only be claimed once. The date is stored as `2006-01-02`, and the month bonus is limited to `day >= monthFirstDay && day < nextMonthFirstDay`, so it does not carry into the next month. Duplicate requests return 409, and an expired or unavailable account returns 403. The streak counts consecutive records from today, or from yesterday when today is not checked in, using up to the latest 62 records.
POST /cloud/register {email,password,cap_token,terms_version,privacy_version} => {msg} sends a verification email. POST /cloud/verify {email,code,cap_token} creates a Free account. POST /cloud/login {email,password,cap_token}, /cloud/logout {}, /cloud/forgot {email,cap_token}, /cloud/reset {email,code,password,cap_token} => {msg}. GET /cloud/config => {email_enabled:boolean,invite_required:false,cap_enabled:true}.

POST /cloud/inspect {base,token,goods} → {goods,name,minimum_quantity,stock,channels:[{id,name,unit,quantity,principal,total,fee}]}. Authenticated read-only preview, no persisted credentials. Unknown stock is null. Monetary amounts are decimal strings. Each platform is selected by its canonical shopApi URL.

Shop responses expose credential status through `has_token` and omit `token`. POST /cloud/shop accepts optional token, blank keeps the saved credential, clear_token=true removes it. POST /cloud/inspect accepts optional token and reports channel_source=known or shop. A quote does not verify channel activation.

## 店铺渠道

`POST /cloud/shop` 提交所选渠道的 ID 数组 `channels`。从 `/cloud/inspect` 返回的全部可用报价中取 `id`，报价对象和单次手续费 `fee` 仅供展示。至少选一个渠道，空数组或未知 ID 返回 400。保存时去重并按 `"1"`（支付宝 PC）、`"4"`（微信 Native）、`"5"`（微信 JSPay）排序。应用的 `shops` 仍只填店铺 ID。同一店铺所有渠道共用一个店铺名额和一套限额。微信优先尝试 4，其次 5，冷却中的渠道后试。

`GET /cloud/state` 中 CatFK 店铺的渠道字段示例

```json
{
  "channels": ["1", "4", "5"],
  "fees": {
    "1": {"rate": "1.8", "minimum": "0.00"},
    "4": {"rate": "2.8", "minimum": "0.00"},
    "5": {"rate": "2.8", "minimum": "0.00"}
  },
  "channel": "1",
  "rate": "1.8",
  "minimum": "0.00"
}
```

新建时可省略 `fees`。每个渠道使用 `fee_defaults[base][id]`，`rate` 为百分数，`minimum` 为元，均用十进制字符串。编辑时按 ID 原样回传 `fees[id]` 的两个字符串才会保留该店铺在同一平台和渠道的历史自定义费率。缺失、留空或更改任一项都会恢复该渠道的预设。已移除渠道的费率会被丢弃。

旧店铺读取时也有 `channels` 和 `fees`。旧字段 `channel`、`rate`、`minimum` 对应第一个渠道。提交 `channels` 后以数组和 `fees` 为准。省略 `channels` 时按旧字段保存为单渠道，会覆盖原有多选。

CatFK shops accept optional principal_limit (decimal CNY, inclusive, principal only). Empty or zero defers to CatFK. Shuzifa ignores this field. single and daily still cap fee-inclusive amounts.

## 订阅

GET /cloud/subscription returns {enabled,days,prices,orders}. POST /cloud/subscribe accepts {plan,method} and returns an order with a same-origin checkout path.

## AI Gateway 接入边界

SelenPay Cloud 只作为金额与支付状态中间件，提供建单、收银台、主动查单和标准回调。AI Gateway 是商户业务系统，负责余额、用户额度、发货、履约和退款业务。SelenPay Cloud 不生成、不校验、不保存兑换码，也不管理 AI Gateway 的业务账本。

标准金额链路可以是 AI Gateway 业务本金 ¥10 → SelenPay 请求 `money=10.00` → 上游数字发可能返回 `pay_amount=10.60` → SelenPay 实际 V1 回调只携带 `money=10.00`。当前回调没有 `pay_amount` 字段。AI Gateway 应保存建单和查单返回的 `fee`、`pay_amount`，并以 `out_trade_no` 和 `param` 自己增加 ¥10 余额或额度。

建议 `out_trade_no` 使用 AI Gateway 唯一充值单号，`param` 使用业务用户 ID 或充值档位。AI Gateway 服务端应验签，再调用 `/api.php` 的 `act=order` 主动查单，核对 PID、双方单号、方式、本金、名称、`param` 和付款状态，在自己的幂等事务中增加余额或额度，事务成功后返回 `success`。金额不一致、重复、迟到或待核实订单不得自动增加余额，充值结果页应以服务端查单和回调为准。
