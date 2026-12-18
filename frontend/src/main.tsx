import { useEffect, useRef, useState, type FormEvent } from 'react'
import { createRoot } from 'react-dom/client'
import {
  ArrowUpRight, BookOpen, Boxes, Check, CircleDollarSign, CreditCard,
  LayoutDashboard, LogOut, ReceiptText, RefreshCw, Settings,
  Store, Webhook, type LucideIcon,
} from 'lucide-react'
import './global.css'
import { api, type PageProps, type State } from './api'
import { Brand, statuses } from './ui'
import Public from './Public'
import Apps from './Apps'
import Orders from './Orders'

const routes = [
  ['', '概览', LayoutDashboard, Overview],
  ['/apps', '应用管理', Boxes, Apps],
  ['/shops', '店铺管理', Store, Apps],
  ['/orders', '订单记录', ReceiptText, Orders],
  ['/webhooks', '回调日志', Webhook, Orders],
  ['/billing', '套餐与用量', CreditCard, Billing],
  ['/settings', '账户设置', Settings, Account],
] as const

const plans = [
  { id: 'free', name: 'Free', quota: 30, apps: 1, shops: 1 },
  { id: 'starter', name: 'Starter', quota: 1000, apps: 3, shops: 2 },
  { id: 'pro', name: 'Pro', quota: 10000, apps: 10, shops: 10 },
  { id: 'business', name: 'Business', quota: 50000, apps: 50, shops: 30 },
]

const pathname = location.pathname.replace(/\/+$/, '')
const current = routes.find(([suffix]) => pathname === `/dashboard${suffix}`)
const planName = (state: State) => plans.find(plan => plan.id === state.plan)?.name ?? state.plan
const expiry = (state: State) => state.expires
  ? `${new Date(state.expires * 1000).toLocaleDateString('zh-CN')} 到期`
  : '长期有效'
const message = (error: unknown) => error instanceof Error ? error.message : '操作失败，请重试'

function Logout() {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  async function logout() {
    setBusy(true)
    setError('')
    try {
      await api('/cloud/logout', {})
      location.replace('/login')
    } catch (error) {
      setError(message(error))
      setBusy(false)
    }
  }
  return <div>
    <button className="btn" onClick={logout} disabled={busy}><LogOut />退出登录</button>
    {error && <p role="alert">{error}</p>}
  </div>
}

function Usage({ state }: Pick<PageProps, 'state'>) {
  const resources: [LucideIcon, string, number, number][] = [
    [ReceiptText, '订单', state.used, state.quota],
    [Boxes, '应用', state.apps.length, state.max_apps],
    [Store, '店铺', state.shops.length, state.max_shops],
  ]
  return <section className="card stack sp-usage">
    <div className="sp-between"><h2>套餐用量</h2><span className="badge">{planName(state)}</span></div>
    {resources.map(([Icon, label, used, limit]) => <div key={label}>
      <div className="sp-between">
        <span className="row"><Icon />{label}</span>
        <span>{used.toLocaleString()} <span className="muted">/ {limit.toLocaleString()}</span></span>
      </div>
      <progress aria-label={`${label}用量`} value={used} max={limit || 1} />
    </div>)}
    <div className="sp-between muted">
      {expiry(state)}
      {pathname === '/dashboard' && <a href="/dashboard/billing">管理套餐 <ArrowUpRight /></a>}
    </div>
  </section>
}

function Overview({ state }: PageProps) {
  const { stats, orders } = state
  return <div className="stack">
    <section className="card sp-hero">
      <div className="sp-eclipse" aria-hidden="true"><i /><i /><i /></div>
      <div className="row"><CircleDollarSign />今日收款金额</div>
      <strong><small>¥</small> {stats.total}</strong>
      <div className="sp-metrics">
        <a href="/dashboard/orders">今日订单<b>{stats.count}</b></a>
        <a href="/dashboard/orders">已支付<b>{stats.paid}</b></a>
        <a href="/dashboard/webhooks">回调重试<b>{stats.retry}</b></a>
      </div>
    </section>
    <div className="sp-columns">
      <section className="card sp-recent">
        <div className="sp-between"><h2>最近订单</h2><a href="/dashboard/orders">全部订单 <ArrowUpRight /></a></div>
        {orders.length ? orders.slice(0, 5).map(order => <div className="sp-order" key={order.trade_no}>
          <div><b>{order.name || order.out_trade_no}</b><small>{order.trade_no}</small></div>
          <span>¥ {order.money}</span>
          <span className="badge" data-paid={order.state === 'paid'}>{statuses[order.state] ?? order.state}</span>
        </div>) : <div className="sp-center">
          <ReceiptText size={32} /><b>暂无订单</b>
          <span className="muted">收到订单后，可在这里查看支付状态。</span>
          <a className="btn" href={state.apps.length ? '/docs' : '/dashboard/apps'}>
            {state.apps.length ? '查看接入文档' : '创建应用'}<ArrowUpRight />
          </a>
        </div>}
      </section>
      <Usage state={state} />
    </div>
  </div>
}

function Billing({ state, refresh }: PageProps) {
  const [code, setCode] = useState('')
  const [busy, setBusy] = useState(false)
  const [success, setSuccess] = useState('')
  const [error, setError] = useState('')
  async function redeem(event: FormEvent) {
    event.preventDefault()
    if (!code.trim() || busy) return
    setBusy(true)
    setError('')
    setSuccess('')
    try {
      const result = await api('/cloud/redeem', { code: code.trim() })
      setCode('')
      setSuccess(result.msg || '兑换成功')
      await refresh()
    } catch (error) {
      setError(message(error))
    } finally {
      setBusy(false)
    }
  }
  return <div className="stack">
    <div className="sp-columns">
      <form className="card stack sp-redeem" onSubmit={redeem}>
        <h2>兑换套餐</h2>
        <p className="muted">邀请测试期间，请向管理员获取兑换码。暂不支持在线购买。</p>
        <label>兑换码<input required autoComplete="off" disabled={busy} value={code}
          onChange={event => setCode(event.target.value)} placeholder="输入套餐兑换码" /></label>
        <button className="btn primary" disabled={!code.trim() || busy}>{busy ? '兑换中…' : '确认兑换'}</button>
        {success && <div role="status">{success}</div>}
        {error && <div role="alert">{error}</div>}
      </form>
      <Usage state={state} />
    </div>
    <section className="card stack">
      <h2>套餐对比</h2>
      <div className="table-wrap"><table>
        <thead><tr><th>套餐</th><th>订单额度</th><th>应用上限</th><th>店铺上限</th></tr></thead>
        <tbody>{plans.map(plan => <tr key={plan.id}>
          <td>{plan.name} {plan.id === state.plan && <span className="badge"><Check />当前</span>}</td>
          <td>{plan.quota.toLocaleString()}</td><td>{plan.apps}</td><td>{plan.shops}</td>
        </tr>)}</tbody>
      </table></div>
    </section>
  </div>
}

function Account({ state }: PageProps) {
  return <section className="card stack sp-account">
    <h2>账户信息</h2>
    <div className="sp-between"><span className="muted">登录邮箱</span>{state.email}</div>
    <div className="sp-between"><span className="muted">当前套餐</span><a href="/dashboard/billing">{planName(state)} · {expiry(state)} <ArrowUpRight /></a></div>
    <div className="sp-between"><span>账户安全</span><a className="btn" href="/forgot">重置密码</a></div>
    <div className="sp-between"><span>当前会话</span><Logout /></div>
  </section>
}

function Dashboard() {
  const [state, setState] = useState<State>()
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(true)
  const pending = useRef<Promise<void> | null>(null)
  function refresh() {
    if (pending.current) return pending.current
    setLoading(true)
    setError('')
    pending.current = api<State>('/cloud/state').then(setState)
      .catch(error => setError(message(error)))
      .finally(() => {
        pending.current = null
        setLoading(false)
      })
    return pending.current
  }
  useEffect(() => {
    document.title = `${current?.[1] ?? '页面不存在'} · SelenPay Cloud`
    void refresh()
    function restore(event: PageTransitionEvent) {
      if (event.persisted) void refresh()
    }
    window.addEventListener('pageshow', restore)
    return () => window.removeEventListener('pageshow', restore)
  }, [])
  const Page = current?.[3]
  return <div className="sp-shell">
    <aside className="sp-sidebar">
      <Brand />
      <nav aria-label="控制台">{routes.map(([suffix, title, Icon]) =>
        <a key={suffix} href={`/dashboard${suffix}`} aria-current={current?.[0] === suffix ? 'page' : undefined}>
          <Icon />{title}
        </a>)}</nav>
      <div className="sp-profile">
        <a href="/dashboard/settings" title={state?.email}>{state?.email}</a>
        <Logout />
      </div>
    </aside>
    <main className="sp-main">
      <header className="sp-between">
        <h1>{current?.[1] ?? '页面不存在'}</h1>
        <div className="row">
          <a href="/docs"><BookOpen />接入文档</a>
          <button className="btn" aria-label="刷新数据" disabled={loading} onClick={refresh}><RefreshCw /></button>
        </div>
      </header>
      {error && <p role="alert">{error}，请刷新重试。</p>}
      {!Page ? <a href="/dashboard">返回概览</a> : state ? <Page state={state} refresh={refresh} />
        : loading && <div className="sp-center" role="status">正在加载控制台…</div>}
    </main>
  </div>
}

createRoot(document.getElementById('root')!).render(
  /^\/dashboard(\/|$)/.test(pathname) ? <Dashboard /> : <Public />,
)
