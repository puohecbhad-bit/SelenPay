import { createElement, useEffect, useRef, useState } from 'react'

type CapElement = HTMLElement & { reset: () => void }

function loadWidget() {
  Object.assign(window, {
    CAP_CUSTOM_WASM_URL: '/assets/cap/cap_wasm_bg.wasm',
    CAP_CUSTOM_HASHWX_URL: '/assets/cap/hashwx.wasm',
  })
  if (customElements.get('cap-widget')) return Promise.resolve()
  return new Promise<void>((resolve, reject) => {
    const script = document.createElement('script')
    script.src = '/assets/cap/widget.js'
    const failed = () => {
      script.remove()
      reject(new Error('人机验证加载失败'))
    }
    script.onerror = failed
    script.onload = () => customElements.get('cap-widget') ? resolve() : failed()
    document.head.append(script)
  })
}

export default function Cap({ onToken }: { onToken: (token: string) => void }) {
  const widget = useRef<CapElement>(null)
  const [status, setStatus] = useState<'loading' | 'ready' | 'failed'>('loading')
  const [error, setError] = useState(false)

  useEffect(() => {
    if (status !== 'loading') return
    let active = true
    loadWidget().then(
      () => { if (active) setStatus('ready') },
      () => { if (active) setStatus('failed') },
    )
    return () => { active = false }
  }, [status])

  useEffect(() => {
    const element = widget.current
    if (!element) return
    const clear = () => onToken('')
    const fail = () => {
      clear()
      setError(true)
      element.reset()
    }
    const solve = (event: Event) => {
      const token = (event as CustomEvent).detail?.token
      if (typeof token !== 'string' || !token.trim()) return fail()
      setError(false)
      onToken(token)
    }
    element.addEventListener('solve', solve)
    element.addEventListener('reset', clear)
    element.addEventListener('error', fail)
    return () => {
      element.removeEventListener('solve', solve)
      element.removeEventListener('reset', clear)
      element.removeEventListener('error', fail)
    }
  }, [status, onToken])

  if (status === 'loading') return <small role="status">正在加载人机验证…</small>
  if (status === 'failed') return <div className="sp-between">
    <small role="alert">人机验证加载失败</small>
    <button className="btn" type="button" onClick={() => setStatus('loading')}>重新加载</button>
  </div>
  return <div className="auth-cap">
    {createElement('cap-widget', {
      ref: widget,
      'data-cap-api-endpoint': '/cloud/cap/',
      'data-cap-lang': 'zh-CN',
      'data-cap-i18n-initial-state': '点击进行人机验证',
      'data-cap-i18n-verifying-label': '验证中…',
      'data-cap-i18n-solved-label': '验证成功',
      'data-cap-i18n-error-label': '验证失败',
      'data-cap-i18n-verify-aria-label': '开始人机验证',
      'data-cap-i18n-verified-aria-label': '人机验证通过',
    })}
    <div className="sp-between">
      {error && <small role="alert">验证失败，请重试。</small>}
      <button type="button" onClick={() => {
        onToken('')
        setError(false)
        widget.current?.reset()
      }}>重新验证</button>
    </div>
  </div>
}
