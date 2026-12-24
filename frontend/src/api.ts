export interface App {
  pid: string
  name: string
  enabled: boolean
  domains: string[]
  methods: string[]
  shops: string[]
  notify_url: string
  return_url: string
  fixed: boolean
}

export interface ShopFee {
  rate: string
  minimum: string
}

export type FeeDefaults = Record<string, Record<string, ShopFee>>

export interface Shop extends ShopFee {
  id: string
  name: string
  base: string
  goods: string
  /** Legacy single channel; mirrors channels[0]. */
  channel: string
  /** All enabled upstream channels for this shop (1/4/5). Older rows may omit it. */
  channels?: string[]
  /** Per-channel platform fee. Older rows may omit it; rate/minimum then apply to `channel`. */
  fees?: Record<string, ShopFee>
  priority: number
  enabled: boolean
  has_token?: boolean
  principal_limit?: string
  single: string
  daily: string
}

export interface Order {
  pid: string
  trade_no: string
  out_trade_no: string
  shop: string
  name: string
  type: string
  money: string
  fee: string
  pay_amount: string
  state: string
  notify: string
  created: number
}

export interface Log {
  trade_no: string
  created: number
  status: number
  elapsed_ms: number
  success: boolean
  attempt: number
  reason: string
}

export interface CheckinState {
  checked_in: boolean
  today: string
  min_reward: number
  max_reward: number
  today_bonus: number
  month_bonus: number
  month_days: number
  streak: number
}

export interface State {
  fee_defaults: FeeDefaults
  email: string
  plan: string
  expires: number
  used: number
  quota: number
  base_quota?: number
  bonus_quota?: number
  checkin?: CheckinState
  max_apps: number
  max_shops: number
  apps: App[]
  shops: Shop[]
  orders: Order[]
  logs: Log[]
  stats: { count: number; paid: number; total: string; retry: number }
}

export interface PageProps {
  state: State
  refresh: () => Promise<void>
  pathname?: string
  search?: string
  navigate?: (path: string) => void
}

export async function api<T = any>(path: string, body?: unknown): Promise<T> {
  const response = await fetch(path, {
    cache: 'no-store',
    method: body === undefined ? 'GET' : 'POST',
    headers: body === undefined ? {} : { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  }).catch(() => { throw new Error('网络连接失败，请稍后重试') })
  if (response.status === 401 && /^\/dashboard(\/|$)/.test(location.pathname)) {
    location.replace('/login')
  }
  const data = await response.json().catch(() => null)
  if (!response.ok || !data || data.error) {
    throw new Error(data?.msg || data?.error || `请求失败（${response.status}）`)
  }
  return data
}
