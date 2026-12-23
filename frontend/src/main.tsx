import { useEffect, useRef, useState } from 'react'
import { createRoot } from 'react-dom/client'
import {
  ArrowUpRight, BookOpen, Boxes, CalendarCheck2, CircleDollarSign, CreditCard,
  LayoutDashboard, LogOut, ReceiptText, RefreshCw, Settings,
  Store, Webhook, type LucideIcon,
} from 'lucide-react'
import './global.css'
import { api, type PageProps, type State } from './api'
import { Brand, CharacterMoon, SiteFooter, statuses } from './ui'
import Public from './Public'
import Apps from './Apps'
import Orders from './Orders'
import Subscription, { plans } from './Subscription'

const routes = [
  ['', '概览', LayoutDashboard, Overview],
  ['/apps', '应用管理', Boxes, Apps],
  ['/shops', '店铺管理', Store, Apps],
  ['/orders', '订单记录', ReceiptText, Orders],
  ['/webhooks', '回调日志', Webhook, Orders],
  ['/billing', '套餐与用量', CreditCard, Billing],
  ['/settings', '账户设置', Settings, Account],
] as const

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

function Usage({ state, refresh }: PageProps) {
  const [busy, setBusy] = useState(false)
  const [notice, setNotice] = useState('')
  const [error, setError] = useState('')
  const resources: [LucideIcon, string, number, number][] = [
    [ReceiptText, '订单', state.used, state.quota],
    [Boxes, '应用', state.apps.length, state.max_apps],
    [Store, '店铺', state.shops.length, state.max_shops],
  ]
  const checkin = state.checkin
  const bonus = state.bonus_quota ?? checkin?.month_bonus ?? 0
  const baseQuota = state.base_quota ?? Math.max(0, state.quota - bonus)
  const expired = state.plan !== 'free' && state.expires > 0 && state.expires * 1000 <= Date.now()
  async function handleCheckin() {
    if (busy || !checkin || checkin.checked_in || expired) return
    setBusy(true)
    setNotice('')
    setError('')
    try {
      const res = await api<{ msg?: string; bonus?: number }>('/cloud/checkin', {})
      setNotice(res.msg || (res.bonus ? `签到成功，随机获得 ${res.bonus} 单当月收单额度` : '签到成功'))
      await refresh()
    } catch (err) {
      setError(message(err))
      await refresh()
    } finally {
      setBusy(false)
    }
  }
  return <section className="card stack sp-usage">
    <div className="sp-between"><h2>套餐用量</h2><span className="badge">{planName(state)}</span></div>
    {resources.map(([Icon, label, used, limit]) => <div key={label}>
      <div className="sp-between">
        <span className="row"><Icon />{label}</span>
        <span>{used.toLocaleString()} <span className="muted">/ {limit.toLocaleString()}</span></span>
      </div>
      <progress aria-label={`${label}用量`} value={used} max={limit || 1} />
      {label === '订单' && bonus > 0 && <small className="sp-quota-note">
        含套餐 {baseQuota.toLocaleString()} 单 + 本月签到 +{bonus.toLocaleString()} 单
      </small>}
    </div>)}
    {checkin && <div className="sp-checkin">
      <div className="sp-between">
        <div className="stack sp-checkin-copy">
          <span className="row"><CalendarCheck2 /><b>每日签到</b>
            {checkin.streak > 1 && <span className="badge">连续 {checkin.streak} 天</span>}
          </span>
          <small>
            {expired ? '套餐已过期，续费后可继续每日签到。'
              : checkin.checked_in
                ? `今日已领 +${checkin.today_bonus} 单 · 本月累计 +${checkin.month_bonus} 单（${checkin.month_days} 天），当月有效`
                : `按北京时间每日一次，随机领取 ${checkin.min_reward}~${checkin.max_reward} 单当月免费收单额度`}
          </small>
        </div>
        <button type="button" className={checkin.checked_in ? 'btn' : 'btn primary'}
          disabled={busy || checkin.checked_in || expired} onClick={handleCheckin}>
          {busy ? '签到中…' : checkin.checked_in ? '今日已签' : '每日签到'}
        </button>
      </div>
      {notice && <small role="status">{notice}</small>}
      {error && <small role="alert">{error}</small>}
    </div>}
    <div className="sp-between muted">
      {expiry(state)}
      {pathname === '/dashboard' && <a href="/dashboard/billing">管理套餐 <ArrowUpRight /></a>}
    </div>
  </section>
}

function Overview({ state, refresh }: PageProps) {
  const { stats, orders } = state
  return <div className="stack">
    <section className="card sp-hero">
      <CharacterMoon />
      <div className="row"><CircleDollarSign />今日已确认订单金额</div>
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
      <Usage state={state} refresh={refresh} />
    </div>
  </div>
}

function Billing(props: PageProps) {
  return <Subscription {...props}><Usage state={props.state} refresh={props.refresh} /></Subscription>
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
      <SiteFooter />
    </main>
  </div>
}

createRoot(document.getElementById('root')!).render(
  /^\/dashboard(\/|$)/.test(pathname) ? <Dashboard /> : <Public />,
)
