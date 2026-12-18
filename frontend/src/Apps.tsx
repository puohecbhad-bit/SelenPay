import { useEffect, useRef, useState, type FormEvent } from 'react'
import { ArrowLeft, Boxes, ExternalLink, KeyRound, Pencil, Plus, Radio, Store, X } from 'lucide-react'
import { api, type App, type FeeDefaults, type PageProps, type Shop, type ShopFee } from './api'
import { CopyValue } from './ui'
import './apps.css'

const shuzifa = 'https://www.shuzifa.com/shopApi'
const catfk = 'https://catfk.com/shopApi'
const platforms = new Map([[shuzifa, '数字发'], [catfk, 'CatFK']])
const merchantPages = new Map([
  [shuzifa, 'https://www.shuzifa.com/merchant/dashboard/workplace'],
  [catfk, 'https://catfk.com/merchant'],
])
const platformName = (base: string) => platforms.get(base) ?? base
const hasToken = (shop: Shop) => shop.has_token === true
const digitalFee = { rate: '6', minimum: '0.10' }
const wechatFee = { rate: '2.8', minimum: '0' }
const fallbackFees: FeeDefaults = {
  [shuzifa]: { '1': digitalFee, '4': digitalFee, '5': digitalFee },
  [catfk]: { '1': { rate: '1.8', minimum: '0' }, '4': wechatFee, '5': wechatFee },
}
function feeText(fee: ShopFee) {
  return `费率 ${Number(fee.rate)}% · 每单最低 ¥${Number(fee.minimum).toFixed(2)}`
}
const channels: Record<string, string> = { '1': '支付宝 PC', '4': '微信 Native', '5': '微信 JSPay' }
const methods: Record<string, string> = { wxpay: '微信支付', alipay: '支付宝' }
const blankShop: Shop = {
  id: '', base: shuzifa, name: '', goods: '', channel: '1', priority: 1, enabled: true,
  rate: '', minimum: '', single: '0', daily: '0',
}
const blankApp: App = {
  pid: '', name: '', domains: [], methods: [], shops: [], notify_url: '', return_url: '',
  enabled: true, fixed: false,
}
const limits = [
  ['single', '单笔实付限额（元）'], ['daily', '每日累计实付限额（元）'],
] as const

type Inspection = {
  goods: string
  name: string
  minimum_quantity: number
  stock: number | null
  channels: {
    id: string; name: string; unit: string; quantity: number
    principal: string; total: string; fee: string
  }[]
}

function productId(base: string, goods: string) {
  if (/^[A-Za-z0-9_-]{1,128}$/.test(goods)) return goods
  const match = goods.match(/^https:\/\/([A-Za-z0-9.]+)\/item\/([A-Za-z0-9_-]{1,128})\/?(?:[?#].*)?$/)
  const host = new URL(base).hostname.replace(/^www\./, '')
  if (!match || ![host, `www.${host}`].includes(match[1].toLowerCase())) {
    throw new Error(`请输入商品 ID 或 ${platformName(base)} 的完整 /item/ 商品链接。`)
  }
  return match[2]
}

function MerchantCenter({ base, close }: { base: string; close: () => void }) {
  const dialog = useRef<HTMLDialogElement>(null)
  const url = merchantPages.get(base)
  useEffect(() => { dialog.current?.showModal() }, [])
  if (!url) return null
  return <dialog ref={dialog} className="card merchant-center" aria-labelledby="merchant-title"
    onCancel={event => { event.stopPropagation(); close() }}>
    <div className="sp-between">
      <div>
        <h2 id="merchant-title">{platformName(base)}商家中心</h2>
        <small>{new URL(url).hostname}</small>
      </div>
      <div className="row">
        <a className="btn" href={url} target="_blank" rel="noopener noreferrer">在新标签打开<ExternalLink /></a>
        <button type="button" className="btn primary" onClick={close}><ArrowLeft />返回配置</button>
      </div>
    </div>
    <p className="muted">请在官方页面登录并创建商品，然后返回配置。SelenPay 不读取官方页面的登录信息。若页面无法加载或登录，请在新标签打开。</p>
    <iframe title={`${platformName(base)}官方商家中心`} src={url}
      sandbox="allow-scripts allow-forms allow-same-origin allow-popups" referrerPolicy="no-referrer" />
  </dialog>
}

function ShopFields({ shop, feeDefaults, inspecting, setInspecting }: {
  shop: Shop; feeDefaults: FeeDefaults; inspecting: boolean; setInspecting: (busy: boolean) => void
}) {
  const [base, setBase] = useState(shop.base)
  const [merchant, setMerchant] = useState(false)
  const [name, setName] = useState<string | undefined>(shop.name)
  const [goods, setGoods] = useState(shop.goods)
  const [channel, setChannel] = useState(shop.channel)
  const [restoreFee, setRestoreFee] = useState(false)
  const preset = feeDefaults?.[base]?.[channel] ?? fallbackFees[base]?.[channel]
  const legacy = !!shop.id && channel === shop.channel && (!preset ||
    Number(shop.rate) !== Number(preset.rate) || Number(shop.minimum) !== Number(preset.minimum))
  const keepFee = legacy && !restoreFee
  const activeFee = keepFee ? shop : preset
  const [result, setResult] = useState<Inspection>()
  const [error, setError] = useState('')
  const [token, setToken] = useState('')
  const [clearToken, setClearToken] = useState(false)
  const savedToken = hasToken(shop)
  const usesToken = !clearToken && (savedToken || !!token.trim())
  const revision = useRef(0)
  const quote = result?.channels.find(item => item.id === channel)
  function invalidate() {
    revision.current++
    setInspecting(false)
    setError('')
    setResult(undefined)
    if (result) setChannel(shop.channel)
  }
  async function inspect() {
    const input = goods.trim()
    const request = ++revision.current
    setInspecting(true)
    setError('')
    try {
      if (!platforms.has(base)) throw new Error('请选择数字发或 CatFK 店铺。')
      productId(base, input)
      const data = await api<Inspection>('/cloud/inspect', { base, token: token.trim(), goods: input })
      if (request !== revision.current) return
      if (!token.trim()) data.channels = data.channels.filter(item => Object.hasOwn(channels, item.id))
      setGoods(data.goods)
      setName(previous => previous?.trim() ? previous : undefined)
      setResult(data)
      setChannel(current => data.channels.find(item => item.id === current)?.id ?? data.channels[0]?.id ?? shop.channel)
    } catch (error) {
      if (request !== revision.current) return
      setResult(undefined)
      setError((error as Error).message)
    } finally {
      if (request === revision.current) setInspecting(false)
    }
  }
  return <>
    <label>店铺名称<input name="name" required value={name ?? result?.name ?? ''}
      onChange={event => setName(event.target.value)} placeholder={shop.id ? '' : '可手动填写或通过自动检测获取'} /></label>
    <label>店铺平台
      {shop.id ? <input readOnly value={platformName(shop.base)} /> :
        <select name="base" value={base} onChange={event => {
          invalidate()
          setToken('')
          setClearToken(false)
          setGoods('')
          setBase(event.target.value)
        }}>
          {Array.from(platforms, ([url, name]) => <option key={url} value={url}>{name}</option>)}
        </select>}
      <small>{base}</small>
      <small>{shop.id ? '已有店铺不能更换平台。如需切换，请新建店铺。' : '切换平台会清空店铺 Token、商品和检测结果。'}</small>
    </label>
    <div className="merchant-entry">
      <button type="button" className="btn" onClick={() => setMerchant(true)}><Store />打开商家中心</button>
      <small>可在官方页面创建商品。{shop.id ? '返回后填写商品 ID。' : '返回后填写商品链接或 ID，即可自动检测，无需店铺 Token。'}</small>
      {merchant && <MerchantCenter base={base} close={() => setMerchant(false)} />}
    </div>
    <div className="product-entry">
      <label>{shop.id ? '商品 ID' : '商品链接或 ID'}
        <input required name="goods" value={goods} onChange={event => { invalidate(); setGoods(event.target.value) }} />
      </label>
      {!shop.id && <button type="button" className="btn" disabled={inspecting} onClick={inspect}>
        <Radio />{inspecting ? '检测中…' : '自动检测'}
      </button>}
    </div>
    {error && <small role="alert">{error}</small>}
    <details key={base} className="shop-advanced">
      <summary>高级设置 · 店铺 Token（{clearToken ? '保存后清除' : token.trim() ? '已填写' : savedToken ? '已配置' : '可选'}）</summary>
      <label>{platformName(base)} 店铺 Token
        <input type="password" name="token" autoComplete="new-password" value={token} disabled={clearToken}
          onChange={event => { invalidate(); setToken(event.target.value) }}
          placeholder={savedToken ? '留空保留原 Token' : '留空使用免 Token 模式'} />
        <small>仅在需要查询店铺已开通的渠道时填写当前平台的 Token。请勿填写密码、验证码、Cookie 或商户密钥。</small>
      </label>
      {savedToken && <label>
        <input type="checkbox" name="clear_token" checked={clearToken} onChange={event => {
          setClearToken(event.target.checked)
          setToken('')
        }} />保存时清除已存 Token，改用免 Token 模式
      </label>}
    </details>
    <label>支付渠道<select name="channel" value={channel} onChange={event => setChannel(event.target.value)}>
      {result?.channels.length
        ? result.channels.map(item => <option key={item.id} value={item.id}>{item.name}（{item.id}）</option>)
        : Object.entries(channels).map(([id, name]) => <option value={id} key={id}>{name}（{id}）</option>)}
    </select></label>
    {!usesToken && <small>免 Token 模式仅查询支付宝 PC（1）、微信 Native（4）、微信 JSPay（5）的报价。获得报价不代表店铺已开通该渠道，请在商家中心确认。</small>}
    <fieldset className="stack">
      <legend>{keepFee ? '原店铺费率' : '平台费率'}</legend>
      <output aria-live="polite">{activeFee ? feeText(activeFee) : '暂无平台费率预设'}</output>
      {keepFee && <input type="hidden" name="keep_fee" value="1" />}
      {legacy && preset && <>
        <label><input type="checkbox" checked={restoreFee} onChange={event => setRestoreFee(event.target.checked)} />恢复平台费率</label>
        <small>{keepFee ? `平台预设为${feeText(preset)}。默认保留原值，切换渠道后使用新渠道的预设。`
          : `保存后将替换原配置（${feeText(shop)}）。`}</small>
      </>}
    </fieldset>
    {result && <section className="shop-quote" aria-live="polite">
      <div className="sp-between">
        <b>{result.name}</b>
        <button type="button" className="btn" onClick={invalidate}>手动配置</button>
      </div>
      <small>最低购买量 {result.minimum_quantity} · 库存 {result.stock ?? '未知'}</small>
      {quote ? <>
        <div>{quote.name} · 单价 ¥{quote.unit} × {quote.quantity}</div>
        <div className="sp-between"><span>本金 ¥{quote.principal}</span><span>手续费 ¥{quote.fee}</span><b>合计 ¥{quote.total}</b></div>
        <small>本次试算仅供参考。平台费率随支付渠道自动匹配，确认后保存。</small>
      </> : <small>未获取到渠道报价，请核对商品或手动配置。</small>}
    </section>}
    {base === catfk && <label>保证金对应的单笔本金上限（元）
      <input name="principal_limit" inputMode="decimal" pattern="[0-9]+(\.[0-9]{1,2})?"
        title="请输入非负金额，最多两位小数" placeholder="可选，留空或填 0 由平台判定"
        defaultValue={shop.id ? shop.principal_limit ?? '' : ''} />
      <small>请填写 CatFK 后台显示的最高可收本金，勿直接填写保证金金额。单笔本金可等于上限，手续费不计入。留空或填 0 由平台判定。</small>
    </label>}
    <div className="grid">
      {limits.map(([field, title]) => <label key={field}>{title}
        <input type="number" min="0" step="0.01" required name={field} defaultValue={shop[field]} />
      </label>)}
      <label>优先级<input required type="number" step="1" name="priority" defaultValue={shop.priority} /></label>
    </div>
    <p className="muted">实付限额包含手续费，填 0 表示不额外限制。优先级数字越小越先使用，同值按店铺 ID 排序。每个渠道请分别配置。</p>
  </>
}

type Challenge = { record: string; value: string; verified: boolean }

function Domains({ initial }: { initial: string[] }) {
  const [domains, setDomains] = useState(initial)
  const [domain, setDomain] = useState('')
  const [challenge, setChallenge] = useState<Challenge>()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  async function verify() {
    const name = domain.trim().toLowerCase()
    if (!name || busy) return
    setError('')
    setBusy(true)
    try {
      const result = await api<Challenge>('/cloud/domain', { domain: name })
      if (result.verified) {
        setDomains(values => [...new Set([...values, name])])
        setDomain('')
        setChallenge(undefined)
      } else {
        setChallenge(result)
      }
    } catch (error) {
      setError((error as Error).message)
    } finally {
      setBusy(false)
    }
  }
  return <fieldset className="stack">
    <legend>已验证域名</legend>
    {!!domains.length && <div className="row">{domains.map(name => <span key={name} className="badge">
      <input type="hidden" name="domains" value={name} />{name}
      <button type="button" aria-label={`移除 ${name}`} onClick={() => setDomains(domains.filter(item => item !== name))}><X /></button>
    </span>)}</div>}
    <div className="domain-entry">
      <input aria-label="添加域名" placeholder="pay.example.com" value={domain} disabled={busy}
        onChange={event => { setDomain(event.target.value); setChallenge(undefined); setError('') }}
        onKeyDown={event => { if (event.key === 'Enter') { event.preventDefault(); void verify() } }} />
      <button type="button" className="btn" disabled={!domain.trim() || busy} onClick={verify}>
        {busy ? '检查中…' : challenge ? '重新验证' : '验证域名'}
      </button>
    </div>
    {challenge ? <div className="stack dns-instructions">
      <p>请在 DNS 服务商处添加以下 TXT 记录，生效后点击“重新验证”。</p>
      <CopyValue label="记录名称" value={challenge.record} />
      <CopyValue label="记录值" value={challenge.value} />
    </div> : <small>每次输入一个精确域名，不含协议、端口和路径。验证通过后自动加入列表。</small>}
    {error && <p role="alert">{error}</p>}
  </fieldset>
}

function AppFields({ app, shops }: { app: App; shops: Shop[] }) {
  return <>
    <fieldset><legend>支付方式</legend><div className="row">
      {Object.entries(methods).map(([id, name]) => <label key={id}>
        <input type="checkbox" name="methods" value={id} defaultChecked={app.methods.includes(id)} />{name}
      </label>)}
    </div></fieldset>
    <fieldset><legend>绑定店铺</legend><div className="row">
      {shops.map(shop => <label key={shop.id}>
        <input type="checkbox" name="shops" value={shop.id} defaultChecked={app.shops.includes(shop.id)} />
        {shop.name} · {platformName(shop.base)} · {channels[shop.channel]}{!shop.enabled && '（已停用）'}
      </label>)}
    </div></fieldset>
    <Domains initial={app.domains} />
    <label>通知地址<input type="url" pattern="https://.+" placeholder="https://" name="notify_url" defaultValue={app.notify_url} /></label>
    <label>返回地址<input type="url" pattern="https://.+" placeholder="https://" name="return_url" defaultValue={app.return_url} /></label>
    <label><input type="checkbox" name="fixed" defaultChecked={app.fixed} />固定通知和返回地址</label>
    <small>固定时必填通知地址，并覆盖下单请求中的两个地址。未固定时，以上配置作为默认值。</small>
  </>
}

type Resource = App | Shop
type Credentials = { pid: string; key?: string }

function Editor({ item, state, close, refresh }: PageProps & {
  item: Resource; close: () => void
}) {
  const dialog = useRef<HTMLDialogElement>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [credentials, setCredentials] = useState<Credentials>()
  const [inspecting, setInspecting] = useState(false)
  const isApp = 'pid' in item
  const exists = isApp ? item.pid : item.id
  useEffect(() => { dialog.current?.showModal() }, [])
  async function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (busy || inspecting) return
    const form = new FormData(event.currentTarget)
    const read = (key: string) => String(form.get(key) ?? '').trim()
    const common = { name: read('name'), enabled: form.has('enabled') }
    const rotate = (event.nativeEvent as SubmitEvent).submitter?.id === 'rotate'
    setBusy(true)
    setError('')
    try {
      if (isApp) {
        const domains = form.getAll('domains').map(String)
        const methods = form.getAll('methods').map(String)
        const shops = form.getAll('shops').map(String)
        const fixed = form.has('fixed')
        const notify_url = read('notify_url')
        const return_url = read('return_url')
        if (!domains.length || !shops.length || !methods.length) throw new Error('请验证域名，选择支付方式并绑定店铺。')
        if (fixed && !notify_url) throw new Error('固定模式需要通知地址。')
        for (const url of [notify_url, return_url]) {
          if (url && !domains.includes(new URL(url).host)) throw new Error('地址须使用列表内的已验证域名。')
        }
        if (rotate && !confirm('将保存当前配置并重置密钥。旧密钥立即失效，后续通知使用新密钥。确定继续？')) return
        const result = await api<Credentials>('/cloud/app', {
          ...common, pid: item.pid, domains, methods, shops, notify_url, return_url, fixed, rotate,
        })
        if (result.key) setCredentials(result)
        else close()
      } else {
        const base = item.id ? item.base : read('base')
        if (!platforms.has(base)) throw new Error('请选择数字发或 CatFK 店铺。')
        const clearToken = hasToken(item) && form.has('clear_token')
        const keepFee = item.id && item.channel === read('channel') && form.has('keep_fee')
        await api('/cloud/shop', {
          ...common, id: item.id, base, token: clearToken ? '' : read('token'),
          ...(clearToken && { clear_token: true }),
          goods: item.id ? read('goods') : productId(base, read('goods')),
          channel: read('channel'), priority: Number(read('priority')),
          rate: keepFee ? item.rate : '', minimum: keepFee ? item.minimum : '',
          principal_limit: base === catfk ? read('principal_limit') : '',
          daily: read('daily'), single: read('single'),
        })
        close()
      }
      await refresh()
    } catch (error) {
      setError((error as Error).message)
    } finally {
      setBusy(false)
    }
  }
  return <dialog ref={dialog} className="card resource-editor" aria-labelledby="editor-title"
    onCancel={event => { if (busy || credentials) event.preventDefault(); else close() }}>
    {credentials?.key ? <div className="stack">
      <h2 id="editor-title">保存应用凭据</h2>
      <p>密钥仅显示一次。请保存在服务端，切勿写入前端代码。</p>
      <CopyValue label="PID" value={credentials.pid} />
      <CopyValue label="KEY" value={credentials.key} />
      <button className="btn primary" onClick={close}>已保存，关闭</button>
    </div> : <form className="stack" onSubmit={save}>
      <div className="sp-between">
        <h2 id="editor-title">{exists ? '编辑' : '新建'}{isApp ? '应用' : '店铺'}</h2>
        <button className="btn" type="button" disabled={busy} aria-label="关闭" onClick={close}><X /></button>
      </div>
      {isApp ? <>
        <label>应用名称<input name="name" required defaultValue={item.name} /></label>
        <AppFields app={item} shops={state.shops} />
      </> : <ShopFields shop={item} feeDefaults={state.fee_defaults} inspecting={inspecting} setInspecting={setInspecting} />}
      <label><input type="checkbox" name="enabled" defaultChecked={item.enabled} />启用{isApp ? '应用' : '店铺'}</label>
      <small>取消启用后保存即可停用，历史订单仍可查单。</small>
      {error && <p role="alert">{error}</p>}
      <div className="sp-between">
        <button className="btn primary" disabled={busy || inspecting}>{busy ? '保存中…' : '保存配置'}</button>
        {isApp && exists && <button className="btn danger" id="rotate" disabled={busy}><KeyRound />保存并重置密钥</button>}
      </div>
    </form>}
  </dialog>
}

function Probe({ id }: { id: string }) {
  const [busy, setBusy] = useState(false)
  const [result, setResult] = useState('')
  const [error, setError] = useState('')
  return <>
    <button className="btn" disabled={busy} onClick={async () => {
      setBusy(true)
      setResult('')
      setError('')
      try {
        setResult((await api('/cloud/probe', { id })).msg)
      } catch (error) {
        setError((error as Error).message)
      } finally {
        setBusy(false)
      }
    }}><Radio />{busy ? '探测中…' : '探测'}</button>
    {result && <small role="status">{result}</small>}
    {error && <small role="alert">{error}</small>}
  </>
}

export default function Apps({ state, refresh }: PageProps) {
  const [portal, setPortal] = useState<string>()
  const isShop = location.pathname.replace(/\/+$/, '').endsWith('/shops')
  const [item, setItem] = useState<Resource>()
  const resources = isShop ? state.shops : state.apps
  const limit = isShop ? state.max_shops : state.max_apps
  const title = isShop ? '店铺' : '应用'
  const Icon = isShop ? Store : Boxes
  const needShop = !isShop && !state.shops.length
  return <div className="stack resources">
    <div className="sp-between">
      <span className="muted">{title}数量　{resources.length} / {limit}</span>
      {needShop ? <a href="/dashboard/shops" className="btn primary">先添加店铺</a>
        : resources.length >= limit ? <a href="/dashboard/billing">已达上限，查看套餐</a>
        : <button className="btn primary" onClick={() => setItem(isShop ? blankShop : blankApp)}><Plus />新建{title}</button>}
    </div>
    {isShop && <div className="stack">
      <div className="row" style={{flexWrap:'wrap'}}>
        {Array.from(platforms, ([url, title]) => <button type="button" key={url} className="btn" onClick={() => setPortal(url)}><Store />{title}商家中心</button>)}
      </div>
      <small>在商家中心创建商品后，点击「新建店铺」，填写商品链接或 ID 即可自动检测，无需店铺 Token。</small>
      {portal && <MerchantCenter base={portal} close={() => setPortal(undefined)} />}
    </div>}
    {!resources.length && <div className="card sp-center">
      <Icon size={32} /><h2>暂无{title}</h2>
      <p className="muted">{isShop ? '添加数字发或 CatFK 店铺，选择已开通的渠道后自动匹配平台费率。' : '创建应用需要绑定店铺并验证回调域名。'}</p>
    </div>}
    <div className="grid">{resources.map(resource => {
      const app = 'pid' in resource
      const id = app ? resource.pid : resource.id
      return <section key={id} className="card stack">
        <div className="sp-between"><h2>{resource.name}</h2>
          <span className="badge" data-paid={resource.enabled}>{resource.enabled ? '已启用' : '已停用'}</span>
        </div>
        <div className="muted">{app ? 'PID' : '店铺 ID'}　{id}</div>
        {app ? <div>
          <p>{resource.methods.map(method => methods[method]).join(' · ')}　{resource.shops.length} 家店铺</p>
          <small>{resource.domains.join('、')}</small>
        </div> : <div>
          <p>{platformName(resource.base)} · {channels[resource.channel]} · 优先级 {resource.priority}</p>
          <p>{feeText(resource)}</p>
          <small>商品 ID　{resource.goods} · {hasToken(resource) ? '已配置 Token' : '免 Token'}</small>
          {!hasToken(resource) && <p className="muted">探测仅核对商品报价，请在商家中心确认渠道已开通。</p>}
          {resource.base === catfk && <p className="muted">
            {Number(resource.principal_limit) > 0
              ? `单笔本金 ≤ ¥${resource.principal_limit}（不含手续费）`
              : '单笔本金上限由平台判定'}
          </p>}
        </div>}
        <div className="row">
          <button className="btn" onClick={() => setItem(resource)}><Pencil />编辑</button>
          {!app && <Probe id={id} />}
        </div>
      </section>
    })}</div>
    {item && <Editor item={item} state={state} refresh={refresh} close={() => setItem(undefined)} />}
  </div>
}
