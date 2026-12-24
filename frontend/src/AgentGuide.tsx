import { useEffect, useRef, useState } from 'react'
import { Bot, Check, Copy, X } from 'lucide-react'
import type { App } from './api'
import { toast } from './theme'

export type ModalOrigin = { x: number; y: number }

export function originFromEvent(event?: { currentTarget?: EventTarget | null; clientX?: number; clientY?: number }): ModalOrigin | undefined {
  if (!event || typeof window === 'undefined') return undefined
  if (typeof event.clientX === 'number' && typeof event.clientY === 'number' && (event.clientX > 0 || event.clientY > 0)) {
    return { x: event.clientX, y: event.clientY }
  }
  const el = event.currentTarget as HTMLElement | null
  if (el && typeof el.getBoundingClientRect === 'function') {
    const r = el.getBoundingClientRect()
    return { x: Math.round(r.left + r.width / 2), y: Math.round(r.top + r.height / 2) }
  }
  return undefined
}

export function modalOriginStyle(origin?: ModalOrigin): React.CSSProperties | undefined {
  if (!origin || typeof window === 'undefined') return undefined
  return {
    ['--origin-x' as string]: `${Math.round(origin.x - window.innerWidth / 2)}px`,
    ['--origin-y' as string]: `${Math.round(origin.y - window.innerHeight / 2)}px`,
  }
}

export function buildAgentPrompt(mode: 'rest' | 'epay', app?: App): string {
  const base = typeof location !== 'undefined' && location.origin.startsWith('http')
    ? location.origin
    : 'https://selenpay.selenapi.com'
  const pid = app?.pid || '<SELENPAY_PID>'
  const methods = app?.methods?.length ? app.methods.join(' / ') : 'wxpay / alipay'
  const defaultMethod = app?.methods?.[0] || 'wxpay'
  const notify = app?.notify_url || 'https://<your-domain>/pay/notify'
  const ret = app?.return_url || 'https://<your-domain>/pay/return'
  const fixedNote = app?.fixed ? '；当前应用已开启固定回调模式，服务端会覆盖请求中的 notify_url / return_url' : ''

  if (mode === 'rest') {
    return `# 接入 SelenPay Cloud（REST JSON 支付链接接口）

请在我的后端项目中接入 SelenPay Cloud 支付接入与异步回调，严格遵守以下契约（SelenPay Cloud 仅作为支付接入与回调中间件，不经手或托管资金，入账与履约由商户后端自行完成）：

## 1. 环境配置（禁止写进前端或提交到 Git）
- \`SELENPAY_BASE_URL=${base}\`
- \`SELENPAY_PID=${pid}\`
- \`SELENPAY_KEY=<从控制台获取的应用密钥>\`
- 可用支付方式：\`${methods}\`
- 通知地址：\`${notify}\`（需为已验证 HTTPS 域名，无重定向${fixedNote}）

## 2. 创建支付订单
- \`POST ${base}/api/v1/payments\`
- Header：\`Authorization: Bearer \${SELENPAY_PID}:\${SELENPAY_KEY}\`、\`Content-Type: application/json\`
- Body（严格唯一键 JSON，拒绝未知字段）：
  \`\`\`json
  {
    "out_trade_no": "业务唯一订单号（1~128位 ASCII 字母、数字及 _.:-）",
    "type": "${defaultMethod}",
    "money": "10.00",
    "name": "商品名称",
    "notify_url": "${notify}",
    "return_url": "${ret}",
    "param": "可选业务透传参数（不含&=）"
  }
  \`\`\`
- 返回字段：\`pid\`、\`trade_no\`、\`out_trade_no\`、\`state\`（\`pending\` / \`paid\` / \`expired\`）、\`money\`（本金）、\`fee\`（渠道费）、\`pay_amount\`（含渠道费实付）；仅在 \`state === "pending"\` 且未过期时返回 \`pay_url\`（收银台链接）、\`checkout_url\`（上游直付地址）、\`qr_code\`（二维码原文，可能为空）、\`qr_image_url\`（二维码图片地址，可能为空）。
- 同 \`out_trade_no\` 相同字段重试幂等返回同一订单；字段不一致、创建中或待核实时返回 HTTP 409。错误统一返回 \`{"error":{"code":"...","message":"..."}}\`。

## 3. 主动查单
- \`GET ${base}/api/v1/payments/{id}\`（默认按 \`trade_no\`，可加 \`?by=out_trade_no\`）
- Header：\`Authorization: Bearer \${SELENPAY_PID}:\${SELENPAY_KEY}\`

## 4. 异步回调验签与幂等履约（GET ${notify}）
1. 先解码一次查询参数并拒绝重复键；取出所有非空参数，排除 \`sign\` 和 \`sign_type\`，按参数名 ASCII 升序拼成 \`k1=v1&k2=v2\`，末尾直接拼 \`\${SELENPAY_KEY}\`，对 UTF-8 字节计算小写 MD5，使用常量时间比对 \`sign\`（且 \`sign_type === "MD5"\`）。
2. 校验 \`trade_status === "TRADE_SUCCESS"\`、\`pid === SELENPAY_PID\`，并向固定网关主动调用 \`GET ${base}/api/v1/payments/{trade_no}\` 二次核对：确认 \`state === "paid"\`，且 \`pid\`、\`trade_no\`、\`out_trade_no\`、\`type\`、\`money\`（两位小数本金）、\`name\`、\`param\` 与本地订单精确一致。
3. 在同一数据库事务中按 \`out_trade_no\` 幂等入账/发货（重复回调只履约一次；若同一 \`out_trade_no\` 对应不同 \`trade_no\` 须停止自动履约并核查）。
4. 事务提交成功后返回 HTTP 2xx，响应体去除首尾空白后必须恰好为纯文本 \`success\`（不要返回 JSON、HTML 或跳转）。

## 5. 安全要求
- 只能由服务端发起建单、查单与验签；不得信任前端传入金额或 \`return_url\` 跳转作为付款依据。
- 回调通知不含 \`pay_amount\` 或 \`fee\`，请以 \`money\` 核对商户本金。
- 日志中禁止打印 \`SELENPAY_KEY\`、完整支付链接或二维码内容。`
  }

  return `# 接入 SelenPay Cloud（易支付 V1 协议）

请在我的后端项目中接入 SelenPay Cloud 易支付 V1 支付接入与异步回调，严格遵守以下契约（SelenPay Cloud 仅作为支付接入与回调中间件，不经手或托管资金，入账与履约由商户后端自行完成）：

## 1. 环境配置（禁止写进前端或提交到 Git）
- \`SELENPAY_BASE_URL=${base}\`
- \`SELENPAY_PID=${pid}\`
- \`SELENPAY_KEY=<从控制台获取的应用密钥>\`
- 可用支付方式：\`${methods}\`
- 通知地址：\`${notify}\`（需为已验证 HTTPS 域名，无重定向${fixedNote}）

## 2. 签名算法（MD5）
将所有非空参数排除 \`sign\` 与 \`sign_type\`，按 key ASCII 升序拼接为 \`k1=v1&k2=v2\`，直接追加 \`\${SELENPAY_KEY}\`，对 UTF-8 字节取小写 MD5 作为 \`sign\`，附带 \`sign_type=MD5\`。

## 3. 下单与查单
- 页面跳转下单：\`POST/GET ${base}/submit.php\`（参数：\`pid, type, out_trade_no, notify_url, return_url, name, money, param, sign, sign_type\`）
- 原生接口下单：\`POST ${base}/mapi.php\`（\`application/x-www-form-urlencoded\`，返回 JSON 含 \`trade_no, payurl, qrcode, fee, pay_amount\`）
- 订单查询：\`POST ${base}/api.php\`（\`application/x-www-form-urlencoded\`，表单传 \`act=order, pid=\${SELENPAY_PID}, key=\${SELENPAY_KEY}, out_trade_no=\${OUT}\`，\`status === 1\` 且 \`trade_status === "TRADE_SUCCESS"\` 为已支付；请用 POST 避免密钥进入 URL 日志）

## 4. 异步回调验签与幂等履约（GET ${notify}）
1. 拒绝重复查询参数，按上述算法校验 \`sign\`（常量时间比较）与 \`sign_type === "MD5"\`。
2. 校验 \`trade_status === "TRADE_SUCCESS"\`、\`pid\` 与本金 \`money\`，并向固定网关 POST \`/api.php\`（\`act=order\`）主动查单核对双方单号、\`type\`、\`money\`、\`name\`、\`param\` 与已支付状态。
3. 在数据库事务内以 \`out_trade_no\` 幂等履约，事务提交后返回 HTTP 2xx 纯文本 \`success\`。
4. 切勿以 \`return_url\` 同步跳转作为发货依据，日志不得输出 \`SELENPAY_KEY\`、支付链接或二维码内容。`
}

export function AgentGuideDialog({ app, apps, origin, close }: {
  app?: App
  apps?: App[]
  origin?: ModalOrigin
  close: () => void
}) {
  const dialog = useRef<HTMLDialogElement>(null)
  const [selectedPid, setSelectedPid] = useState(app?.pid ?? apps?.[0]?.pid ?? '')
  const [mode, setMode] = useState<'rest' | 'epay'>('rest')
  const [copied, setCopied] = useState(false)
  const [closing, setClosing] = useState(false)

  useEffect(() => {
    dialog.current?.showModal()
  }, [])

  function dismiss() {
    if (closing) return
    setClosing(true)
    window.setTimeout(() => close(), 170)
  }

  const activeApp = app ?? apps?.find(item => item.pid === selectedPid) ?? apps?.[0]
  const prompt = buildAgentPrompt(mode, activeApp)

  async function copyPrompt() {
    try {
      await navigator.clipboard.writeText(prompt)
      setCopied(true)
      toast.success('已复制 Agent 接入提示词')
      window.setTimeout(() => setCopied(false), 2200)
    } catch {
      toast.error('复制失败，请手动全选下方内容复制')
    }
  }

  return <dialog ref={dialog} className="card sp-dialog agent-dialog"
    data-closing={closing}
    style={modalOriginStyle(origin)}
    aria-labelledby="agent-guide-title"
    onClick={e => { if (e.target === dialog.current) dismiss() }}
    onCancel={e => { e.preventDefault(); dismiss() }}>
    <div className="stack" style={{ gap: 14 }}>
      <div className="sp-between">
        <div className="row" style={{ gap: 8 }}>
          <Bot size={18} style={{ color: 'var(--primary)' }} />
          <h2 id="agent-guide-title">Agent 一键接入{activeApp ? ` · ${activeApp.name}` : ''}</h2>
        </div>
        <button type="button" className="btn icon-btn" aria-label="关闭" onClick={dismiss}><X size={15} /></button>
      </div>

      <div className="sp-between">
        <div className="row" style={{ gap: 8 }}>
          <div className="n-tabs-rail" role="tablist" aria-label="接入协议">
            <button type="button" role="tab" aria-selected={mode === 'rest'} onClick={() => setMode('rest')}>
              REST JSON（推荐）
            </button>
            <button type="button" role="tab" aria-selected={mode === 'epay'} onClick={() => setMode('epay')}>
              易支付 V1
            </button>
          </div>
          {!app && apps && apps.length > 1 && <select className="agent-app-select" aria-label="选择应用"
            value={selectedPid} onChange={e => setSelectedPid(e.target.value)}>
            {apps.map(item => <option key={item.pid} value={item.pid}>{item.name} ({item.pid})</option>)}
          </select>}
        </div>
        <button type="button" className="btn primary" onClick={copyPrompt}>
          {copied ? <Check size={15} /> : <Copy size={15} />}
          {copied ? '已复制' : '一键复制提示词'}
        </button>
      </div>

      <small>复制后粘贴给 Claude Code / Codex / Cursor 等 AI 助手即可自动对接。</small>
      <pre className="agent-prompt-box" tabIndex={0}><code>{prompt}</code></pre>
    </div>
  </dialog>
}
