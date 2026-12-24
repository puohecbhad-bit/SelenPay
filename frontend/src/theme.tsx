import { useEffect, useState } from 'react'
import { AlertCircle, CheckCircle2, Info } from 'lucide-react'

export type Theme = 'light' | 'dark'
const STORAGE_KEY = 'selenpay-theme'

export function getInitialTheme(): Theme {
  if (typeof window === 'undefined') return 'light'
  try {
    const saved = localStorage.getItem(STORAGE_KEY)
    if (saved === 'light' || saved === 'dark') return saved
  } catch {}
  return 'light'
}

export function applyTheme(theme: Theme) {
  if (typeof document === 'undefined') return
  document.documentElement.dataset.theme = theme
  const meta = document.querySelector('meta[name="theme-color"]')
  if (meta) meta.setAttribute('content', theme === 'dark' ? '#101014' : '#ffffff')
  try { localStorage.setItem(STORAGE_KEY, theme) } catch {}
}

export function useTheme() {
  const [theme, setTheme] = useState<Theme>(getInitialTheme)
  useEffect(() => { applyTheme(theme) }, [theme])
  const toggle = () => setTheme(current => current === 'dark' ? 'light' : 'dark')
  return { theme, setTheme, toggle }
}

export type ToastTone = 'success' | 'error' | 'info'
type ToastItem = { id: number; tone: ToastTone; text: string }
type Listener = (items: ToastItem[]) => void

let seq = 0
let items: ToastItem[] = []
const listeners = new Set<Listener>()

function emit() {
  for (const fn of listeners) fn([...items])
}

export function pushToast(tone: ToastTone, text: string, duration = 3200) {
  if (typeof window === 'undefined' || !text) return
  const id = ++seq
  items = [...items.slice(-4), { id, tone, text }]
  emit()
  window.setTimeout(() => {
    items = items.filter(item => item.id !== id)
    emit()
  }, duration)
}

export const toast = {
  success: (text: string) => pushToast('success', text),
  error: (text: string) => pushToast('error', text, 4200),
  info: (text: string) => pushToast('info', text),
}

export function ToastHost() {
  const [list, setList] = useState<ToastItem[]>([])
  useEffect(() => {
    listeners.add(setList)
    return () => { listeners.delete(setList) }
  }, [])
  if (!list.length) return null
  return <div className="n-message-container" aria-live="polite" aria-atomic="true">
    {list.map(item => <div key={item.id} className="n-message" data-tone={item.tone} role="status">
      {item.tone === 'success' ? <CheckCircle2 size={16} />
        : item.tone === 'error' ? <AlertCircle size={16} />
        : <Info size={16} />}
      <span>{item.text}</span>
    </div>)}
  </div>
}
