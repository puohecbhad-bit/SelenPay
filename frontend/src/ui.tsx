import { createElement, useEffect, useState } from 'react'
import { Check, Copy, Moon } from 'lucide-react'

const supportEmail = 'support@selenpay.selenapi.com'

export function SupportEmail() {
  return <a href={`mailto:${supportEmail}`}>{supportEmail}</a>
}

export function SiteFooter() {
  return <footer className="sp-between muted site-footer">
    <div>SelenPay Cloud 由个人独立运营<br /><SupportEmail /></div>
    <nav aria-label="页脚">
      <a href="/docs">接入文档</a><a href="/terms">服务条款</a><a href="/privacy">隐私政策</a>
      <a href="/dashboard">控制台</a>
    </nav>
  </footer>
}

export function CharacterMoon() {
  useEffect(() => {
    if (customElements.get('selen-moon') || document.querySelector('script[src="/assets/moon.js"]')) return
    const script = document.createElement('script')
    script.type = 'module'
    script.src = '/assets/moon.js'
    document.head.append(script)
  }, [])
  return createElement('selen-moon', { 'aria-hidden': true })
}

export function Brand() {
  return <a className="sp-brand" href="/"><Moon fill="currentColor" />SelenPay <span>Cloud</span></a>
}

export function CopyValue({ label, value }: { label: string; value: string }) {
  const [result, setResult] = useState('')
  return <div className="stack" style={{ gap: 6 }}>
    <div className="sp-between">
      {label}
      <button type="button" className="btn" onClick={async () => {
        try {
          await navigator.clipboard.writeText(value)
          setResult('已复制')
        } catch {
          setResult('请手动复制')
        }
      }}>{result === '已复制' ? <Check /> : <Copy />}{result || '复制'}</button>
    </div>
    <code style={{ overflowWrap: 'anywhere', userSelect: 'all' }}>{value}</code>
  </div>
}

export const statuses: Record<string, string> = {
  creating: '创建中', pending: '待支付', expired: '已过期', paid: '已支付', unknown: '待核实',
}
