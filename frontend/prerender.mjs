// Serve readable documents on the first request, including with JavaScript off.
// Build the downloadable example from the same string that readers see.
import { createServer } from 'vite'
import { createElement } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { readFile, writeFile } from 'node:fs/promises'

const output = '../cloudstatic/'
const shell = await readFile(output + 'index.html', 'utf8')
for (const [route, title] of Object.entries({ docs: '接入文档', terms: '服务条款', privacy: '隐私政策' })) {
  const server = await createServer({ server: { middlewareMode: true, hmr: false, watch: null }, appType: 'custom', optimizeDeps: { noDiscovery: true } })
  try {
    globalThis.location = new URL('/' + route, 'https://selenpay.selenapi.com')
    const { default: Page } = await server.ssrLoadModule('/src/Public.tsx')
    const body = renderToStaticMarkup(createElement(Page))
    if (!body.includes('<h1') || !body.includes('support@selenpay.selenapi.com') || body.includes('待运营方')) throw Error('Incomplete ' + route)
    const html = shell.replace('<title>SelenPay Cloud</title>', '<title>' + title + ' · SelenPay Cloud</title>')
      .replace('<div id="root"></div>', () => '<div id="root">' + body + '</div>')
    await writeFile(output + route + '.html', html)
    if (route === 'docs') {
      const { paymentExample } = await server.ssrLoadModule('/src/paymentExample.ts')
      if (!paymentExample?.includes('def sign(')) throw Error('Missing example')
      await writeFile(output + 'merchant.py', paymentExample + '\n')
    }
  } finally {
    await server.close()
  }
}
