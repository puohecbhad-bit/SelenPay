import { useEffect, useRef, useState, type FormEvent } from 'react'
import { ArrowLeft, Bot, Boxes, Copy, ExternalLink, KeyRound, Pencil, Plus, Radio, Store, X } from 'lucide-react'
import { api, type App, type FeeDefaults, type PageProps, type Shop, type ShopFee } from './api'
import { AgentGuideDialog, modalOriginStyle, originFromEvent, type ModalOrigin } from './AgentGuide'
import { toast } from './theme'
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
const channelOrder = Object.keys(channels)
const methods: Record<string, string> = { wxpay: '微信支付', alipay: '支付宝' }
const methodName = (id: string) => methods[id] ?? id
const channelMethod: Record<string, string> = { '1': 'alipay', '4': 'wxpay', '5': 'wxpay' }
const sortChannels = (ids: Iterable<string>) => channelOrder.filter(id => new Set(ids).has(id))
const shopChannelList = (shop: Shop) => sortChannels(shop.channels?.length ? shop.channels : [shop.channel])
const shopFee = (shop: Shop, id: string): ShopFee | undefined =>
  shop.fees?.[id] ?? (id === shop.channel ? shop : undefined)
const shopMethods = (shop: Shop) => new Set(shopChannelList(shop).map(id => channelMethod[id]))
const channelNames = (shop: Shop) => shopChannelList(shop).map(id => channels[id] ?? id).join(' · ')
function shopFeeText(shop: Shop) {
  const list = shopChannelList(shop).map(id => [id, shopFee(shop, id)] as const)
  const texts = new Set(list.map(([, fee]) => fee ? feeText(fee) : ''))
  if (texts.size <= 1) return [...texts][0] || '暂无平台费率预设'
  return list.map(([id, fee]) => `${channels[id]}：${fee ? feeText(fee) : '暂无预设'}`).join('；')
}
/** Methods the app accepts that none of its enabled bound shops can serve. */
function uncoveredMethods(appMethods: string[], boundIds: string[], shops: Shop[]) {
  const served = new Set<string>()
  for (const shop of shops) {
    if (shop.enabled && boundIds.includes(shop.id)) shopMethods(shop).forEach(method => served.add(method))
  }
  return appMethods.filter(method => !served.has(method))
}
/** Enabled apps bound to this shop that would newly lose coverage after saving `nextShop`. */
function newlyUncoveredApps(apps: App[], shops: Shop[], nextShop: Shop) {
  if (!nextShop.id) return []
  const updated = shops.map(item => item.id === nextShop.id ? nextShop : item)
  return apps.filter(app => app.enabled && app.shops.includes(nextShop.id)).flatMap(app => {
    const before = new Set(uncoveredMethods(app.methods, app.shops, shops))
    const lost = uncoveredMethods(app.methods, app.shops, updated).filter(id => !before.has(id))
    return lost.length ? [{ app, methods: lost }] : []
  })
}
const blankShop: Shop = {
  id: '', base: shuzifa, name: '', goods: '', channel: '1', channels: ['1'], priority: 1, enabled: true,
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

function MerchantCenter({ base, origin, close }: { base: string; origin?: ModalOrigin; close: () => void }) {
  const dialog = useRef<HTMLDialogElement>(null)
  const [closing, setClosing] = useState(false)
  const url = merchantPages.get(base)
  useEffect(() => { dialog.current?.showModal() }, [])
  function dismiss() {
    if (closing) return
    setClosing(true)
    window.setTimeout(() => close(), 170)
  }
  if (!url) return null
  return <dialog ref={dialog} className="card sp-dialog merchant-center"
    data-closing={closing}
    style={modalOriginStyle(origin)}
    aria-labelledby="merchant-title"
    onClick={event => { if (event.target === dialog.current) dismiss() }}
    onCancel={event => { event.preventDefault(); event.stopPropagation(); dismiss() }}>
    <div className="sp-between">
      <div>
        <h2 id="merchant-title">{platformName(base)}商家中心</h2>
        <small>{new URL(url).hostname}</small>
      </div>
      <div className="row">
        <a className="btn" href={url} target="_blank" rel="noopener noreferrer">在新标签打开<ExternalLink /></a>
        <button type="button" className="btn primary" onClick={dismiss}><ArrowLeft />返回配置</button>
      </div>
    </div>
    <p className="muted">在官方页面登录并创建商品；无法加载时请在新标签打开（不读取登录态）。</p>
    <iframe title={`${platformName(base)}官方商家中心`} src={url}
      sandbox="allow-scripts allow-forms allow-same-origin allow-popups" referrerPolicy="no-referrer" />
  </dialog>
}

function ShopFields({ shop, enabled, apps, shops, feeDefaults, inspecting, setInspecting }: {
  shop: Shop; enabled: boolean; apps: App[]; shops: Shop[]; feeDefaults: FeeDefaults; inspecting: boolean; setInspecting: (busy: boolean) => void
}) {
  const [base, setBase] = useState(shop.base)
  const [merchantOrigin, setMerchantOrigin] = useState<ModalOrigin | null>(null)
  const [name, setName] = useState<string | undefined>(shop.name)
  const [goods, setGoods] = useState(shop.goods)
  const savedChannels = shopChannelList(shop)
  const [selected, setSelected] = useState<string[]>(savedChannels)
  const [touched, setTouched] = useState(false)
  const [restoreFee, setRestoreFee] = useState(false)
  const presetFor = (id: string) => feeDefaults?.[base]?.[id] ?? fallbackFees[base]?.[id]
  // A channel keeps its custom fee only when the shop already had it and it differs from the preset.
  const legacyChannels = shop.id ? selected.filter(id => {
    const old = savedChannels.includes(id) ? shopFee(shop, id) : undefined
    const preset = presetFor(id)
    return !!old && (!preset || Number(old.rate) !== Number(preset.rate) || Number(old.minimum) !== Number(preset.minimum))
  }) : []
  const legacy = legacyChannels.length > 0
  const keepFee = legacy && !restoreFee
  const feeRows = selected.map(id => {
    const kept = keepFee && legacyChannels.includes(id)
    return { id, kept, fee: kept ? shopFee(shop, id) : presetFor(id) }
  })
  const toggleChannel = (id: string, on: boolean) => {
    setTouched(true)
    setSelected(current => sortChannels(on ? [...current, id] : current.filter(item => item !== id)))
  }
  const [result, setResult] = useState<Inspection>()
  const [error, setError] = useState('')
  const [token, setToken] = useState('')
  const [clearToken, setClearToken] = useState(false)
  const savedToken = hasToken(shop)
  const usesToken = !clearToken && (savedToken || !!token.trim())
  const revision = useRef(0)
  const inspectedGoods = useRef('')
  const quotes = result?.channels.filter(item => selected.includes(item.id)) ?? []
  const affectedApps = newlyUncoveredApps(apps, shops, {
    ...shop, enabled, channel: selected[0] ?? '', channels: selected,
  })
  function invalidate() {
    revision.current++
    setInspecting(false)
    setError('')
    setResult(undefined)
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
      // Preselect quoted channels only on the first untouched detection for a product; preserve manual edits on re-detect.
      const found = data.channels.map(item => item.id)
      const sameGoods = inspectedGoods.current === data.goods
      inspectedGoods.current = data.goods
      setSelected(current => {
        const kept = sortChannels(current.filter(id => found.includes(id)))
        return (touched || shop.id || sameGoods) ? kept : sortChannels(found.length ? found : current)
      })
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
          setTouched(false)
          setSelected(savedChannels)
          inspectedGoods.current = ''
          setBase(event.target.value)
        }}>
          {Array.from(platforms, ([url, name]) => <option key={url} value={url}>{name}</option>)}
        </select>}
      <small>{base}</small>
      <small>{shop.id ? '已有店铺不能更换平台。如需切换，请新建店铺。' : '切换平台会清空店铺 Token、商品和检测结果。'}</small>
    </label>
    <div className="merchant-entry">
      <button type="button" className="btn" onClick={e => setMerchantOrigin(originFromEvent(e) ?? { x: window.innerWidth / 2, y: window.innerHeight / 2 })}>
        <Store />打开商家中心
      </button>
      <small>{shop.id ? '创建或查看商品 ID' : '创建商品后填链接或 ID 即可自动检测'}</small>
      {merchantOrigin && <MerchantCenter base={base} origin={merchantOrigin} close={() => setMerchantOrigin(null)} />}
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
    <fieldset className="stack">
      <legend>支付渠道（可多选）</legend>
      <div className="row" style={{ flexWrap: 'wrap' }}>
        {(result?.channels.length
          ? result.channels.map(item => [item.id, item.name] as const)
          : Object.entries(channels)
        ).map(([id, name]) => <label key={id}>
          <input type="checkbox" name="channels" value={id} checked={selected.includes(id)}
            onChange={event => toggleChannel(id, event.target.checked)} />{name}（{id}）
        </label>)}
      </div>
      <small>同一商品在店铺里开通的渠道都可以勾上，只占用 1 个店铺额度。微信同时勾选 Native 与 JSPay 时，先用 Native，不可用时自动改用 JSPay。</small>
      {!selected.length && <small role="alert">请至少选择一个支付渠道。</small>}
      {!!affectedApps.length && <p role="alert" className="coverage-warning">
        保存后，以下已启用应用将失去对应支付方式的可用店铺：
        {affectedApps.map(({ app, methods: lost }) => `${app.name}（${lost.map(methodName).join('、')}）`).join('；')}。
      </p>}
    </fieldset>
    {!usesToken && <small>免 Token 模式仅查询支付宝 PC（1）、微信 Native（4）、微信 JSPay（5）的报价。获得报价不代表店铺已开通该渠道，请在商家中心确认。</small>}
    <fieldset className="stack">
      <legend>{keepFee ? '原店铺费率' : '平台费率'}</legend>
      <output aria-live="polite" className="stack">
        {feeRows.length ? feeRows.map(row => <span key={row.id}>
          {channels[row.id] ?? row.id}：{row.fee ? feeText(row.fee) : '暂无平台费率预设'}{row.kept && '（原值）'}
        </span>) : '选择渠道后显示费率'}
      </output>
      {keepFee && <input type="hidden" name="keep_fee" value="1" />}
      {legacy && <>
        <label><input type="checkbox" checked={restoreFee} onChange={event => setRestoreFee(event.target.checked)} />恢复平台费率</label>
        <small>{keepFee ? '标注「原值」的渠道默认保留原费率，新勾选的渠道使用平台预设。'
          : '保存后这些渠道将改用平台预设费率。'}</small>
      </>}
    </fieldset>
    {result && <section className="shop-quote" aria-live="polite">
      <div className="sp-between">
        <b>{result.name}</b>
        <button type="button" className="btn" onClick={invalidate}>手动配置</button>
      </div>
      <small>最低购买量 {result.minimum_quantity} · 库存 {result.stock ?? '未知'}</small>
      {quotes.length ? <>
        {quotes.map(quote => <div key={quote.id} className="stack">
          <div>{quote.name} · 单价 ¥{quote.unit} × {quote.quantity}</div>
          <div className="sp-between"><span>本金 ¥{quote.principal}</span><span>手续费 ¥{quote.fee}</span><b>合计 ¥{quote.total}</b></div>
        </div>)}
        <small>本次试算仅供参考。平台费率随支付渠道自动匹配，确认后保存。</small>
      </> : <small>{result.channels.length ? '勾选渠道后显示试算。' : '未获取到渠道报价，请核对商品或手动配置。'}</small>}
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
    <p className="muted">实付限额包含手续费，填 0 表示不额外限制。优先级数字越小越先使用，同值按店铺 ID 排序。限额按店铺统计，所有渠道共用。</p>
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
  const [picked, setPicked] = useState(app.methods)
  const [bound, setBound] = useState(app.shops)
  const toggle = (list: string[], id: string, on: boolean) => on ? [...new Set([...list, id])] : list.filter(item => item !== id)
  const missing = uncoveredMethods(picked, bound, shops)
  return <>
    <fieldset><legend>支付方式</legend><div className="row">
      {Object.entries(methods).map(([id, name]) => <label key={id}>
        <input type="checkbox" name="methods" value={id} checked={picked.includes(id)}
          onChange={event => setPicked(toggle(picked, id, event.target.checked))} />{name}
      </label>)}
    </div></fieldset>
    <fieldset><legend>绑定店铺</legend><div className="row">
      {shops.map(shop => <label key={shop.id}>
        <input type="checkbox" name="shops" value={shop.id} checked={bound.includes(shop.id)}
          onChange={event => setBound(toggle(bound, shop.id, event.target.checked))} />
        {shop.name} · {platformName(shop.base)} · {channelNames(shop)}{!shop.enabled && '（已停用）'}
      </label>)}
    </div>
      {!!missing.length && !!bound.length && <p role="alert" className="coverage-warning">
        已勾选{missing.map(id => methods[id]).join('、')}，但绑定的已启用店铺都没有对应渠道，这类订单会提示「无可用渠道」。
        请绑定开通了{missing.map(id => methods[id]).join('、')}的店铺，或取消勾选该支付方式。
      </p>}
    </fieldset>
    <Domains initial={app.domains} />
    <label>通知地址<input type="url" pattern="https://.+" placeholder="https://" name="notify_url" defaultValue={app.notify_url} /></label>
    <label>返回地址<input type="url" pattern="https://.+" placeholder="https://" name="return_url" defaultValue={app.return_url} /></label>
    <label><input type="checkbox" name="fixed" defaultChecked={app.fixed} />固定通知和返回地址</label>
    <small>固定时必填通知地址，并覆盖下单请求中的两个地址。未固定时，以上配置作为默认值。</small>
  </>
}

type Resource = App | Shop
type Credentials = { pid: string; key?: string }

function Editor({ item, origin, state, close, refresh, onCreatedShop }: PageProps & {
  item: Resource; origin?: ModalOrigin; close: () => void; onCreatedShop?: (name: string) => void
}) {
  const dialog = useRef<HTMLDialogElement>(null)
  const [busy, setBusy] = useState(false)
  const [closing, setClosing] = useState(false)
  const [error, setError] = useState('')
  const [credentials, setCredentials] = useState<Credentials>()
  const [inspecting, setInspecting] = useState(false)
  const [enabled, setEnabled] = useState(item.enabled)
  const isApp = 'pid' in item
  const exists = isApp ? item.pid : item.id
  useEffect(() => { dialog.current?.showModal() }, [])
  function dismiss() {
    if (closing || busy) return
    setClosing(true)
    window.setTimeout(() => close(), 170)
  }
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
        const missing = uncoveredMethods(methods, shops, state.shops)
        if (missing.length && !confirm(`绑定的店铺没有${missing.map(id => methodName(id)).join('、')}渠道，这类订单将无法创建。仍要保存吗？`)) return
        for (const url of [notify_url, return_url]) {
          if (url && !domains.includes(new URL(url).host)) throw new Error('地址须使用列表内的已验证域名。')
        }
        if (rotate && !confirm('将保存当前配置并重置密钥。旧密钥立即失效，后续通知使用新密钥。确定继续？')) return
        const result = await api<Credentials>('/cloud/app', {
          ...common, pid: item.pid, domains, methods, shops, notify_url, return_url, fixed, rotate,
        })
        toast.success(exists ? '应用配置已保存' : '应用已创建')
        if (result.key) setCredentials(result)
        else dismiss()
      } else {
        const base = item.id ? item.base : read('base')
        if (!platforms.has(base)) throw new Error('请选择数字发或 CatFK 店铺。')
        const clearToken = hasToken(item) && form.has('clear_token')
        const picked = sortChannels(form.getAll('channels').map(String))
        if (!picked.length) throw new Error('请至少选择一个支付渠道。')
        const affected = newlyUncoveredApps(state.apps, state.shops, {
          ...item, enabled: common.enabled, channel: picked[0], channels: picked,
        })
        if (affected.length) {
          const detail = affected.map(({ app, methods: lost }) => `${app.name}（${lost.map(methodName).join('、')}）`).join('；')
          if (!confirm(`保存后以下已启用应用将缺少可用店铺：${detail}，对应订单会建单失败。仍要保存吗？`)) return
        }
        // Only resubmit an old custom fee for channels the shop already had; the server re-applies presets otherwise.
        const fees: Record<string, ShopFee> = {}
        if (item.id && form.has('keep_fee')) {
          for (const id of picked) {
            const old = shopChannelList(item).includes(id) ? shopFee(item, id) : undefined
            if (old) fees[id] = { rate: old.rate, minimum: old.minimum }
          }
        }
        const first = fees[picked[0]]
        await api('/cloud/shop', {
          ...common, id: item.id, base, token: clearToken ? '' : read('token'),
          ...(clearToken && { clear_token: true }),
          goods: item.id ? read('goods') : productId(base, read('goods')),
          channel: picked[0], channels: picked, fees, priority: Number(read('priority')),
          rate: first?.rate ?? '', minimum: first?.minimum ?? '',
          principal_limit: base === catfk ? read('principal_limit') : '',
          daily: read('daily'), single: read('single'),
        })
        if (!item.id) onCreatedShop?.(common.name)
        toast.success(item.id ? '店铺配置已保存' : '店铺已创建')
        dismiss()
      }
      await refresh()
    } catch (error) {
      setError((error as Error).message)
    } finally {
      setBusy(false)
    }
  }
  return <dialog ref={dialog} className="card sp-dialog resource-editor"
    data-closing={closing}
    style={modalOriginStyle(origin)}
    aria-labelledby="editor-title"
    onClick={event => { if (event.target === dialog.current && !busy && !credentials) dismiss() }}
    onCancel={event => { event.preventDefault(); if (!busy && !credentials) dismiss() }}>
    {credentials?.key ? <div className="stack">
      <h2 id="editor-title">保存应用凭据</h2>
      <p>密钥仅显示一次，请保存在服务端，切勿写入前端。</p>
      <CopyValue label="PID" value={credentials.pid} />
      <CopyValue label="KEY" value={credentials.key} />
      <button className="btn primary" onClick={dismiss}>已保存，关闭</button>
    </div> : <form className="stack" onSubmit={save}>
      <div className="sp-between">
        <h2 id="editor-title">{exists ? '编辑' : '新建'}{isApp ? '应用' : '店铺'}</h2>
        <button className="btn icon-btn" type="button" disabled={busy} aria-label="关闭" onClick={dismiss}><X size={15} /></button>
      </div>
      {isApp ? <>
        <label>应用名称<input name="name" required defaultValue={item.name} /></label>
        <AppFields app={item} shops={state.shops} />
      </> : <ShopFields shop={item} enabled={enabled} apps={state.apps} shops={state.shops} feeDefaults={state.fee_defaults} inspecting={inspecting} setInspecting={setInspecting} />}
      <label><input type="checkbox" name="enabled" checked={enabled} onChange={event => setEnabled(event.target.checked)} />启用{isApp ? '应用' : '店铺'}</label>
      {error && <p role="alert">{error}</p>}
      <div className="sp-between">
        <button className="btn primary" disabled={busy || inspecting}>{busy ? '保存中…' : '保存配置'}</button>
        {isApp && exists && <button className="btn danger" id="rotate" disabled={busy}><KeyRound />保存并重置密钥</button>}
      </div>
    </form>}
  </dialog>
}

function Probe({ id, onResult }: { id: string; onResult: (msg: { tone: 'status' | 'alert'; text: string }) => void }) {
  const [busy, setBusy] = useState(false)
  return <button type="button" className="btn btn-sm" disabled={busy} onClick={async () => {
    setBusy(true)
    try {
      const msg = (await api('/cloud/probe', { id })).msg
      onResult({ tone: 'status', text: msg })
      toast.success(msg)
    } catch (error) {
      const msg = (error as Error).message
      onResult({ tone: 'alert', text: msg })
      toast.error(msg)
    } finally {
      setBusy(false)
    }
  }}><Radio size={13} />{busy ? '探测中…' : '探测'}</button>
}

export default function Apps({ state, refresh, pathname, navigate }: PageProps) {
  const [portal, setPortal] = useState<{ base: string; origin?: ModalOrigin }>()
  const currentPath = (pathname ?? location.pathname).replace(/\/+$/, '')
  const isShop = currentPath.endsWith('/shops')
  const [editorState, setEditorState] = useState<{ item: Resource; origin?: ModalOrigin }>()
  const [agentTarget, setAgentTarget] = useState<{ app: App; origin?: ModalOrigin }>()
  const [created, setCreated] = useState('')
  const [probeNotes, setProbeNotes] = useState<Record<string, { tone: 'status' | 'alert'; text: string }>>({})
  const [keyword, setKeyword] = useState('')
  const [statusFilter, setStatusFilter] = useState<'all' | 'enabled' | 'disabled'>('all')
  const resources = isShop ? state.shops : state.apps
  const limit = isShop ? state.max_shops : state.max_apps
  const title = isShop ? '店铺' : '应用'
  const Icon = isShop ? Store : Boxes
  const needShop = !isShop && !state.shops.length
  const go = (to: string) => (e: React.MouseEvent<HTMLAnchorElement>) => {
    if (navigate && to.startsWith('/dashboard')) { e.preventDefault(); navigate(to) }
  }
  const q = keyword.trim().toLowerCase()
  const filtered = resources.filter(resource => {
    if (statusFilter === 'enabled' && !resource.enabled) return false
    if (statusFilter === 'disabled' && resource.enabled) return false
    if (!q) return true
    const id = 'pid' in resource ? resource.pid : resource.id
    const extra = 'pid' in resource ? resource.domains.join(' ') : `${resource.goods} ${platformName(resource.base)}`
    return `${resource.name} ${id} ${extra}`.toLowerCase().includes(q)
  })
  async function copyId(label: string, id: string) {
    try {
      await navigator.clipboard.writeText(id)
      toast.success(`已复制 ${label}：${id}`)
    } catch {
      toast.error('复制失败，请手动复制')
    }
  }
  return <div className="stack resources">
    <div className="tunnel-toolbar">
      <div className="n-tabs-rail" role="tablist" aria-label="资源切换">
        <a href="/dashboard/apps" role="tab" aria-selected={!isShop} onClick={go('/dashboard/apps')}>
          <Boxes size={15} /> 应用管理 ({state.apps.length}/{state.max_apps})
        </a>
        <a href="/dashboard/shops" role="tab" aria-selected={isShop} onClick={go('/dashboard/shops')}>
          <Store size={15} /> 店铺管理 ({state.shops.length}/{state.max_shops})
        </a>
      </div>
      <div className="row">
        {isShop && Array.from(platforms, ([url, label]) => <button type="button" key={url} className="btn"
          onClick={e => setPortal({ base: url, origin: originFromEvent(e) })}><Store size={14} />{label === 'CatFK' ? 'CatFK 商家中心' : `${label}商家中心`}</button>)}
        {needShop ? <a href="/dashboard/shops" onClick={go('/dashboard/shops')} className="btn primary">先添加店铺</a>
          : resources.length >= limit ? <a className="btn" href="/dashboard/billing" onClick={go('/dashboard/billing')}>已达上限 ({resources.length}/{limit}) · 升级套餐</a>
          : <button className="btn primary" onClick={e => setEditorState({ item: isShop ? blankShop : blankApp, origin: originFromEvent(e) })}><Plus size={15} />新建{title}</button>}
      </div>
    </div>

    {!!resources.length && <div className="tunnel-filters">
      <input className="tunnel-search" type="search" value={keyword}
        onChange={e => setKeyword(e.target.value)}
        placeholder={isShop ? '搜索店铺名、ID、商品 ID…' : '搜索应用名、PID、域名…'} />
      <div className="n-tabs-rail" role="tablist" aria-label="状态筛选">
        {([['all', '全部'], ['enabled', '已启用'], ['disabled', '已停用']] as const).map(([key, label]) =>
          <button key={key} type="button" role="tab" aria-selected={statusFilter === key}
            onClick={() => setStatusFilter(key)}>{label}</button>)}
      </div>
      <small className="muted">显示 {filtered.length} / {resources.length} 项</small>
    </div>}

    {isShop && portal && <MerchantCenter base={portal.base} origin={portal.origin} close={() => setPortal(undefined)} />}
    {isShop && created && <div className="card coverage-notice" role="status">
      <div className="sp-between">
        <b>店铺「{created}」已创建</b>
        <button type="button" className="btn btn-sm" aria-label="关闭提示" onClick={() => setCreated('')}><X size={14} /></button>
      </div>
      <p>新店铺需在应用的「编辑 → 绑定店铺」中勾选后才会生效。</p>
      {state.apps.length ? <a className="btn primary btn-sm" href="/dashboard/apps" onClick={go('/dashboard/apps')}>去绑定应用</a>
        : <a className="btn primary btn-sm" href="/dashboard/apps" onClick={go('/dashboard/apps')}>去创建应用</a>}
    </div>}

    {!resources.length ? <div className="card sp-center">
      <Icon size={30} style={{ color: 'var(--muted)' }} /><h2>暂无{title}</h2>
    </div> : !filtered.length ? <div className="card sp-center">
      <b>没有匹配的{title}</b>
      <button type="button" className="btn btn-sm" onClick={() => { setKeyword(''); setStatusFilter('all') }}>清除筛选</button>
    </div> : <div className="tunnel-grid">{filtered.map(resource => {
      const app = 'pid' in resource
      const id = app ? resource.pid : resource.id
      return <section key={id} className="tunnel-card">
        <div className="tunnel-card-head">
          <div className="tunnel-card-title">
            <span className="natfrp-dot" data-tone={resource.enabled ? 'success' : 'default'} aria-hidden="true" />
            <h2 title={resource.name}>{resource.name}</h2>
          </div>
          <div className="row" style={{ gap: 6 }}>
            <button type="button" className="tunnel-id-btn" title={`点击复制 ${app ? 'PID' : '店铺 ID'}`}
              onClick={() => void copyId(app ? 'PID' : '店铺 ID', id)}>
              #{id.length > 10 ? `${id.slice(0, 8)}…` : id} <Copy size={11} />
            </button>
            <span className="badge" data-tone={resource.enabled ? 'success' : 'default'}>{resource.enabled ? '已启用' : '已停用'}</span>
          </div>
        </div>
        <div className="tunnel-card-body">
          {app ? <>
            <div className="channel-chips">
              {resource.methods.map(m => <span key={m} className="badge" data-tone={m === 'alipay' ? 'info' : 'success'}>{methods[m]}</span>)}
              <span className="badge">{resource.shops.length} 家店铺</span>
              {resource.fixed && <span className="badge" data-tone="warning">固定回调</span>}
            </div>
            <div className="tunnel-meta">
              <div className="tunnel-meta-row"><span>PID</span><b>{resource.pid}</b></div>
              <div className="tunnel-meta-row"><span>回调域名</span><span>{resource.domains.join('、')}</span></div>
            </div>
            {(() => {
              const missing = uncoveredMethods(resource.methods, resource.shops, state.shops)
              return !!missing.length && <p role="alert" className="coverage-warning">
                {missing.map(id => methods[id]).join('、')}没有可用的已绑定店铺，这类订单会建单失败。请编辑应用绑定对应店铺。
              </p>
            })()}
          </> : <>
            <div className="channel-chips">
              <span className="badge">{platformName(resource.base)}</span>
              {shopChannelList(resource).map(cid => <span key={cid} className="badge" data-tone={cid === '1' ? 'info' : 'success'}>
                {channels[cid] ?? cid}
              </span>)}
              <span className="badge">优先级 {resource.priority}</span>
            </div>
            <div className="tunnel-meta">
              <div className="tunnel-meta-row"><span>商品 ID</span><b>{resource.goods}</b></div>
              <div className="tunnel-meta-row"><span>平台费率</span><span>{shopFeeText(resource)}</span></div>
              <div className="tunnel-meta-row"><span>接入模式</span><span>{hasToken(resource) ? '已配置 Token' : '免 Token'}</span></div>
              {resource.base === catfk && <div className="tunnel-meta-row">
                <span>CatFK 本金上限</span>
                <span>{Number(resource.principal_limit) > 0 ? `≤ ¥${resource.principal_limit}` : '由平台判定'}</span>
              </div>}
            </div>
            {resource.enabled && !state.apps.some(item => item.shops.includes(resource.id)) &&
              <p role="alert" className="coverage-warning">未绑定任何应用，不会被使用。请在<a href="/dashboard/apps" onClick={go('/dashboard/apps')}>应用管理</a>里勾选它。</p>}
          </>}
        </div>
        <div className="tunnel-card-foot">
          <button className="btn btn-sm" onClick={e => setEditorState({ item: resource, origin: originFromEvent(e) })}>
            <Pencil size={13} />编辑配置
          </button>
          <div className="row" style={{ gap: 6 }}>
            {app ? <button type="button" className="btn btn-sm"
              onClick={e => setAgentTarget({ app: resource, origin: originFromEvent(e) })}>
              <Bot size={13} />Agent 接入
            </button> : <Probe id={id} onResult={note => setProbeNotes(prev => ({ ...prev, [id]: note }))} />}
          </div>
          {!app && probeNotes[id] && <small className="tunnel-probe-note" role={probeNotes[id].tone}>{probeNotes[id].text}</small>}
        </div>
      </section>
    })}</div>}
    {editorState && <Editor item={editorState.item} origin={editorState.origin} state={state} refresh={refresh}
      close={() => setEditorState(undefined)} onCreatedShop={setCreated} />}
    {agentTarget && <AgentGuideDialog app={agentTarget.app} origin={agentTarget.origin} close={() => setAgentTarget(undefined)} />}
  </div>
}
