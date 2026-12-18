// Lunar near-side albedo from the Selen homepage, based on NASA's
// Scientific Visualization Studio LRO CGI Moon Kit.
const texture = new Image()
texture.src = new URL('./moon-albedo.webp', import.meta.url).href
const surface = texture.decode().then(() => texture).catch(() => null)
const ramp = ' .:;+*oO#%@'
const motion = matchMedia('(prefers-reduced-motion: reduce)')

// Sample the lunar map once per resize. Each row of text has roughly twice
// the height of a column, so the disc stays round even at small sizes.
function sample(image, width, height) {
  const map = document.createElement('canvas')
  map.width = width
  map.height = height
  const ctx = map.getContext('2d', { willReadFrequently: true })
  if (image) ctx.drawImage(image, 0, 0, width, height)
  const pixels = ctx.getImageData(0, 0, width, height).data
  const cells = []
  for (let row = 0; row < height; row++) {
    for (let col = 0; col < width; col++) {
      const x = (2 * col + 1) / width - 1
      const y = (2 * row + 1) / height - 1
      if (x*x + y*y >= 1) continue
      const z = Math.sqrt(1 - x*x - y*y)
      const light = Math.max(0, .87*z - .38*x - .32*y)
      const albedo = image ? pixels[(row * width + col) * 4] / 255 : .5
      const tone = Math.max(.12, (albedo - .15) * 1.85) * Math.sqrt(2 * light / (light + z))
      const grain = Math.sin(col*78.23 + row*12.57) * .09
      cells.push({ col, row, tone: tone + grain, phase: x*6 + y*3 })
    }
  }
  return cells
}

class SelenMoon extends HTMLElement {
  canvas = document.createElement('canvas')
  observer = new ResizeObserver(() => this.draw())
  visibility = new IntersectionObserver(([entry]) => {
    this.visible = entry.isIntersecting
    this.draw()
  })
  draw = () => {
    clearTimeout(this.timer)
    const size = this.clientWidth
    if (!size || !this.visible || !this.isConnected || this.image === undefined) return
    const ratio = Math.min(2, window.devicePixelRatio || 1)
    const rows = Math.max(16, Math.round(size / (size < 260 ? 8 : 11)))
    const cols = Math.round(rows * 1.7)
    const cells = sample(this.image, cols, rows)
    const canvas = this.canvas
    canvas.width = canvas.height = Math.round(size * ratio)
    const ctx = canvas.getContext('2d')
    ctx.scale(ratio, ratio)
    ctx.font = `500 ${size / rows}px monospace`
    ctx.textAlign = 'center'
    ctx.textBaseline = 'middle'
    ctx.fillStyle = '#fff'
    const paint = () => {
      ctx.clearRect(0, 0, size, size)
      const t = performance.now() / 1600
      for (const {col, row, tone, phase} of cells) {
        const wave = motion.matches ? 0 : Math.sin(t + phase) * .06
        const level = Math.min(1, Math.max(.04, tone + wave))
        ctx.globalAlpha = .3 + .7 * level
        const glyph = ramp[Math.max(1, Math.round(level * (ramp.length - 1)))]
        ctx.fillText(glyph, (col + .5) * size / cols, (row + .5) * size / rows)
      }
      if (!motion.matches) this.timer = setTimeout(paint, 175)
    }
    paint()
  }
  connectedCallback() {
    this.canvas.style.cssText = 'display:block;width:100%;height:auto'
    this.replaceChildren(this.canvas)
    this.observer.observe(this)
    this.visibility.observe(this)
    motion.addEventListener('change', this.draw)
    surface.then(image => { this.image = image; this.draw() })
  }
  disconnectedCallback() {
    clearTimeout(this.timer)
    motion.removeEventListener('change', this.draw)
    this.observer.disconnect()
    this.visibility.disconnect()
  }
}
customElements.define('selen-moon', SelenMoon)
