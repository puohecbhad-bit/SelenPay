import { createElement, useEffect, useRef, useState } from 'react'
import { Check, Copy, Moon, Sun } from 'lucide-react'
import { toast, type Theme } from './theme'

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

export function Brand({ compact = false }: { compact?: boolean }) {
  return <a className="sp-brand" href="/" aria-label="SelenPay Cloud 首页">
    <span className="sp-brand-mark"><Moon fill="currentColor" size={18} /></span>
    {!compact && <span className="sp-brand-text">SELENPAY <em>Cloud</em></span>}
  </a>
}

export function ThemeToggle({ theme, onToggle }: { theme: Theme; onToggle: () => void }) {
  return <button type="button" className="btn icon-btn theme-toggle"
    aria-label={theme === 'dark' ? '切换到浅色模式' : '切换到深色模式'}
    title={theme === 'dark' ? '切换到浅色模式' : '切换到深色模式'}
    onClick={onToggle}>
    <span className="theme-icon" data-theme={theme}>
      {theme === 'dark' ? <Sun size={16} /> : <Moon size={16} />}
    </span>
  </button>
}

// SakuraFrp-inspired swirling orbital starfield canvas. Respects prefers-reduced-motion.
export function Starfield({ className = '', density = 260 }: { className?: string; density?: number }) {
  const ref = useRef<HTMLCanvasElement>(null)
  useEffect(() => {
    const canvas = ref.current
    if (!canvas || typeof window === 'undefined') return
    const ctx = canvas.getContext('2d')
    if (!ctx) return
    const reduced = window.matchMedia('(prefers-reduced-motion: reduce)').matches
    let frame = 0
    let w = 0
    let h = 0
    let cx = 0
    let cy = 0
    let diag = 1
    type Star = { offset: number; speed: number; radius: number; phase: number; color: string }
    let stars: Star[] = []

    const build = () => {
      const rect = canvas.getBoundingClientRect()
      const dpr = Math.min(2, window.devicePixelRatio || 1)
      w = Math.max(1, Math.round(rect.width))
      h = Math.max(1, Math.round(rect.height))
      canvas.width = Math.round(w * dpr)
      canvas.height = Math.round(h * dpr)
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
      cx = w / 2
      cy = h / 2
      diag = Math.hypot(cx, cy) || 1
      const count = w < 640 ? Math.round(density * 0.55) : density
      stars = Array.from({ length: count }, () => {
        const offset = Math.random() * diag * 1.15
        const alpha = Math.min(0.9, Math.max(0.18, offset / diag))
        const g = 140 + Math.floor(Math.random() * 115)
        const b = 185 + Math.floor(Math.random() * 70)
        return {
          offset,
          speed: 0.25 + Math.random() * 0.95,
          radius: 0.7 + Math.random() * 1.9,
          phase: Math.random() * Math.PI * 2,
          color: `rgba(255,${g},${b},${alpha.toFixed(2)})`,
        }
      })
    }

    const paint = (time: number) => {
      const t = time * 0.00014
      ctx.clearRect(0, 0, w, h)
      for (const s of stars) {
        const angle = s.phase + t * s.speed
        const x = cx + Math.sin(angle) * s.offset
        const y = cy + Math.cos(angle) * s.offset
        ctx.fillStyle = s.color
        ctx.beginPath()
        ctx.arc(x, y, s.radius, 0, Math.PI * 2)
        ctx.fill()
      }
      if (!reduced) frame = requestAnimationFrame(paint)
    }

    build()
    if (reduced) paint(0)
    else frame = requestAnimationFrame(paint)
    const ro = new ResizeObserver(build)
    ro.observe(canvas)
    return () => {
      cancelAnimationFrame(frame)
      ro.disconnect()
    }
  }, [density])
  return <canvas ref={ref} className={`sf-stars ${className}`.trim()} aria-hidden="true" />
}

export function CopyValue({ label, value }: { label: string; value: string }) {
  const [result, setResult] = useState('')
  return <div className="stack" style={{ gap: 6 }}>
    <div className="sp-between">
      <span className="muted" style={{ fontSize: 13 }}>{label}</span>
      <button type="button" className="btn btn-sm" onClick={async () => {
        try {
          await navigator.clipboard.writeText(value)
          setResult('已复制')
          toast.success(`已复制${label}`)
          setTimeout(() => setResult(''), 2000)
        } catch {
          setResult('请手动复制')
          toast.error('无法写入剪贴板，请手动复制')
        }
      }}>{result === '已复制' ? <Check size={14} /> : <Copy size={14} />}{result || '复制'}</button>
    </div>
    <code className="code-box" style={{ overflowWrap: 'anywhere', userSelect: 'all' }}>{value}</code>
  </div>
}

export const statuses: Record<string, string> = {
  creating: '创建中', pending: '待支付', expired: '已过期', paid: '已支付', unknown: '待核实',
}

export type TagTone = 'success' | 'info' | 'warning' | 'error' | 'default'

export function statusTone(state: string): TagTone {
  switch (state) {
    case 'paid':
    case 'success':
      return 'success'
    case 'pending':
    case 'creating':
    case 'sending':
    case 'waiting':
      return 'info'
    case 'unknown':
    case 'retry':
      return 'warning'
    case 'expired':
    case 'failed':
      return 'error'
    default:
      return 'default'
  }
}
