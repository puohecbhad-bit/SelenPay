export const byId = id => document.getElementById(id)
export const states = new Map(Object.entries({
  creating: '创建中', unknown: '待核实', pending: '待支付',
  expired: '已过期', paid: '已支付', failed: '支付失败'
}))
export const method = type => ({ wxpay: '微信支付', alipay: '支付宝' })[type] ?? type
export const yuan = value => value == null || value === '' ? '—' : `¥${value}`

export async function request(path, body) {
  const headers = { Accept: 'application/json' }
  if (body) headers['Content-Type'] = 'application/json'
  const response = await fetch(path, {
    method: body ? 'POST' : 'GET', headers, body: JSON.stringify(body),
    credentials: 'same-origin', cache: 'no-store', redirect: 'error', signal: AbortSignal.timeout(15000)
  }).catch(() => { throw new Error('请求未完成，请刷新核实最新状态。') })
  const data = await response.json().catch(() => null)
  if (!response.ok || !data) {
    const error = new Error(data?.msg || '无法读取服务响应，请稍后重试。')
    error.status = response.status
    throw error
  }
  return data
}
