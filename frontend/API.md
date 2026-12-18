# SelenPay Cloud 控制台接口

所有接口同源，写请求使用 JSON。金额以元为单位传入十进制字符串，时间为 Unix 秒。列表为空时返回空数组。
GET /cloud/state => {email:string,plan:string,expires:number (0 free),used:number,quota:number,max_apps:number,max_shops:number,apps:App[],shops:Shop[],orders:Order[],logs:Log[],stats:{count:number,paid:number,total:string,retry:number}} last 100 orders/logs, stats today. plan ids free starter pro business.
App={pid,name,enabled:boolean,domains:string[],methods:string[] (wxpay,alipay),shops:string[] (shop IDs),notify_url,return_url,fixed:boolean}. Shop={id,name,base,goods,channel,priority:number,enabled:boolean,rate,minimum,single,daily}. Other fields string. POST /cloud/app sends App (empty pid new, rotate:true rotates) returns {pid,key?} show once. POST /cloud/shop sends Shop plus token (blank keep, id empty new) => {id}. POST /cloud/probe {id} => {msg}. Disable instead of delete. POST /cloud/domain {domain} => {record,value,verified:boolean} DNS TXT issue or recheck. Verified domains required.
Order={pid,trade_no,out_trade_no,shop,name,type,money,fee,pay_amount,state,notify,created:number}. Log={trade_no,created:number,status:number,elapsed_ms:number,success:boolean,attempt:number,reason:string}. POST /cloud/check or /cloud/resend {trade_no} => {msg}. GET /cloud/orders?page=1&q=... => {orders:Order[]} 50/page. GET /cloud/logs?page=1&q=... => {logs:Log[]} q exact trade_no (orders also out_trade_no). POST /cloud/redeem {code} => {msg}. 仅兼容历史账户，新用户购买套餐使用 /cloud/subscribe。
POST /cloud/register {email,password,cap_token,terms_version,privacy_version} => {msg} sends a verification email. POST /cloud/verify {email,code,cap_token} creates a Free account. POST /cloud/login {email,password,cap_token}, /cloud/logout {}, /cloud/forgot {email,cap_token}, /cloud/reset {email,code,password,cap_token} => {msg}. GET /cloud/config => {email_enabled:boolean,invite_required:false,cap_enabled:true}.

POST /cloud/inspect {base,token,goods} → {goods,name,minimum_quantity,stock,channels:[{id,name,unit,quantity,principal,total,fee}]}. Authenticated read-only preview, no persisted credentials. Unknown stock is null. Monetary amounts are decimal strings. Each platform is selected by its canonical shopApi URL.

Shop responses include has_token only. POST /cloud/shop accepts optional token, blank keeps the saved credential, clear_token=true removes it. POST /cloud/inspect accepts optional token and reports channel_source=known or shop. A quote does not verify channel activation.

GET /cloud/state includes fee_defaults[base][channel] with decimal strings rate (percent) and minimum (CNY). New shops and channel changes use these defaults. Send empty strings for both fields to reset legacy custom fees, or resubmit the stored pair unchanged to retain it on the same channel.

CatFK shops accept optional principal_limit (decimal CNY, inclusive, principal only). Empty or zero defers to CatFK. Shuzifa ignores this field. single and daily still cap fee-inclusive amounts.

GET /cloud/subscription returns {enabled,days,prices,orders}. POST /cloud/subscribe accepts {plan,method} and returns an order with a same-origin checkout path.
